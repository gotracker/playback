# Direct stereo mixing

Configure the sampler once. The default route preserves tracker panning.
For each successful tick, read the mixed floating-point frames or encode them
into a reusable PCM buffer. The example assumes a configured machine named
`player` and a synchronous `io.Writer` named `out`.

```go
s := sampler.NewSampler(48000, 2, 1, nil)
s.Stereo = &mixing.StereoMixer{
    Frames: make([]mixing.StereoFrame, 0, 2048),
}
pcm := make([]byte, 0, 2048*4)
for {
    err := player.Tick(s)
    if errors.Is(err, song.ErrStopSong) {
        return nil
    }
    if err != nil {
        return err
    }
    pcm = s.Stereo.AppendPCM16LE(pcm[:0])
    if _, err := out.Write(pcm); err != nil {
        return err
    }
}
```

For a custom mix, set the following callback before starting playback.
This example swaps the two output rows for the first software voice.
Each coefficient is a signed gain. Rows are destinations and columns are
the left and right inputs after the existing center and width stage.

```go
s.Stereo.Route = func(slot int, a mixing.StereoMatrix) mixing.StereoMatrix {
    if slot == 0 {
        a[0], a[1] = a[1], a[0]
    }
    return a
}
```

## Audio buses

Leave `StereoMixer.Graph` nil for the original single-bus path. A graph is
optional on the direct stereo sampler, including when using `pull`. It does
not change premix stems. For example, before the tick loop above, send
instrument 1 to a dry group and to a shared room at a quarter level:

```go
const (
    instrumentBus = iota
    dryGroup
    room
    master
)
identity := mixing.BusMatrix{{1}, {0, 1}}
toMaster := mixing.BusSend{To: master, Matrix: identity}
graph, err := mixing.NewBusGraph([]mixing.Bus{
    {Kind: mixing.InstrumentBus, Channels: 2, Sends: []mixing.BusSend{
        {To: dryGroup, Matrix: identity},
        {To: room, Matrix: mixing.BusMatrix{{.25}, {0, .25}}},
    }},
    {Kind: mixing.GroupBus, Channels: 2, Sends: []mixing.BusSend{toMaster}},
    {Kind: mixing.AuxiliaryBus, Channels: 2, Sends: []mixing.BusSend{toMaster},
        Effects: []mixing.BusEffect{mixing.Reverb(48000, 750*time.Millisecond)}},
    {Kind: mixing.MasterBus, Channels: 2},
}, 2048)
if err != nil {
    return err
}
plan, err := graph.PrepareSources(mixing.SourceRoutes{
    Instruments: map[int][]mixing.BusSend{1: {{To: instrumentBus, Matrix: identity}}},
})
if err != nil {
    return err
}
if err := graph.SetSources(plan); err != nil {
    return err
}
s.Stereo.Graph = graph
```

Bus indices are positions in the declaration. Use one master with no outgoing
sends. Each bus has 1, 2 or 4 channels. Each `BusMatrix[output][input]` is a
signed finite gain. The compiler skips zeros, preserves send, row and column
order, and rejects invalid lanes and zero-delay cycles, including self-sends.
Processors run in a stable dependency order, once per bus per block of frames.
Put feedback inside an effect, not on an edge between buses.

Each software voice advances once. Sends see the stereo pair **after** voice
inserts, channel filters, width, panning and `Stereo.Route`. Omit the dry send
for wet-only audio. A zero `Stereo.Route` silences all sends for that voice.
Unmapped voices and hardware go straight to the master. The final gain is
applied once, after master effects and hardware adjustments.

- `SourceRoutes.Slots` uses zero-based render slots and takes precedence over
  `Instruments`, which uses one-based tracker numbers. Instrument routes follow
  sampled voices into past-note slots. Custom streams can implement
  `InstrumentNumber() int`. An explicitly empty send list mutes while advancing.
- Prepare the graph and plans outside rendering. Size the graph reservation
  and `StereoMixer.Frames` for the largest tick; larger ticks grow buffers.
  Plans own their compiled taps. `PrepareSources` and `SetSources` can run on
  a control goroutine. Each `Begin` snapshots the latest published plan for
  the whole tick. `SetSources(nil)` restores direct inputs. Swapping plans
  keeps effect history; a plan belongs to its graph only.
- Give each playback stream its own graph. Only the render owner may process
  it or replace `StereoMixer.Graph` between ticks. Rebuilding the graph starts
  fresh effect state. Do not copy a graph or mutate live processors.

### Shared effects and tails

`Bus.Effects` runs in slice order. Each `BusEffect` factory prepares a private
`BusProcessor` for the bus width. `Process` modifies the active lanes of
`[]volume.StaticMatrix` in place. Accept arbitrary block lengths and silence;
do not retain the frames. `TailFrames()` declares the maximum additional
frames after the last nonzero input. Serial durations add; parallel paths use
the longest duration reaching the master. Disconnected buses do not extend it.

- `mixing.Delay(spacing, repeats, decay)` is wet-only. Positive spacing is in
  frames. The first echo has unity gain, and each subsequent echo is scaled
  by `decay` in `[-1, 1]`. The tail is `spacing * repeats` frames.
- `mixing.Reverb(rate, decay)` is a wet-only room with four feedback delay
  lines per channel. Use the output sample rate and at least 50 ms of decay.
- For an impulse response, import
  `github.com/gotracker/playback/mixing/convolution` and use
  `convolution.New(ir)` or `convolution.New(leftIR, rightIR)`. Supply one
  nonempty `[]volume.Volume` for all lanes or one per lane, at the output
  rate. The processor includes tap zero; omit a dry tap in a wet-only IR.
  Preparation copies the responses and allocates the FFT plans and per-lane
  state. The first 128 taps run directly, with 128-frame FFT partitions for
  later taps and no additional block latency. The longest IR length minus one
  sets the tail. Only this optional package imports Gonum's pure-Go FFT.

When `Tick` returns `song.ErrStopSong`, process any remaining tail **before**
returning from the loop. `Drain` uses the last master gain without advancing
the tracker or invoking `OnStereo`. Consume each borrowed block immediately:

```go
for s.Stereo.Drain() {
    pcm = s.Stereo.AppendPCM16LE(pcm[:0])
    if _, err := out.Write(pcm); err != nil {
        return err
    }
}
```

`graph.TailFrames()` reports the remaining bus duration, excluding any
upstream note tails. `Drain` processes note tails first, including when
there is no graph. For native output, read
`frames, channels := graph.MasterFrames()` after a successful tick or drain.
The frames are borrowed until the next `Begin`. Mono masters average direct
stereo inputs; quad takes direct stereo on the front pair. `StereoMixer.Frames`
and pull output always use the stereo fold: mono at equal power or quad at the
average of front and rear on each side.

### Spatial sends

`mixing.SpatialMatrix(inputs, outputs, azimuth, distance)` prepares a point
source matrix for mono, stereo or quad. Use two inputs for a voice send.
Azimuth is in radians, zero ahead and positive to the right. Distance must be
positive; gain is unity through one unit, then falls with inverse square.
Stereo pans at equal power; quad interpolates between adjacent speakers
(lane order front left, front right, rear left, rear right). The source lanes
are averaged, so use an explicit matrix to preserve discrete stereo or route
opposite-phase channels independently.

Run `go test ./mixing -run '^$' -bench '^BenchmarkBusGraph$' -benchmem` from
the playback module to compare a 16-voice direct mix, two sends per voice,
shared delay plus room, and one second of convolution at 48 kHz.

## Voice pools and virtualization

The default is unlimited physical rendering. Both stereo and premix render
foreground and past notes in slot order. A past note is a note that survived
a new-note action, not necessarily a virtual voice. A fading note can still
produce audio. Hardware synthesis follows software voices and is never
virtualized per note.

To opt in, configure `github.com/gotracker/playback/player/machine/settings`
before creating a machine. For example, to target 16 physical voices:

```go
var user settings.UserSettings
user.Reset()
user.VoiceBudget = settings.VoiceBudget{
  MaxPhysical: 16,
  ProtectTicks: 1,
  HoldTicks: 2,
  Hysteresis: 0.10,
}
player, err := machine.NewMachine(data, user)
if err != nil {
  return err
}
```

`MaxPhysical: 0` bypasses selection entirely. Negative fields and non-finite
hysteresis are rejected. The other values shown are the defaults for a
positive budget. Selection runs once per rendered tick, before mixing:

1. Preserve sources that cannot safely skip audio work. They consume budget
  first and can exceed it if necessary. This includes page-backed streams,
  unknown sources, OPL2 and filters requiring exact history. Draining effects
  run separately.
2. Prefer new foreground attacks for `ProtectTicks`. The most recent change
   between physical and virtual is held for `HoldTicks`, subject to protected
  attacks and mandatory physical voices. A held virtual voice can fill a
  vacant slot but cannot displace another candidate. For simultaneous
  attacks beyond capacity the normal ranking breaks ties.
3. Higher `Priority(slot int) int` wins (nil means equal priority). Then rank
   by absolute final voice volume times estimated dry plus auxiliary gain.
   Gains follow the compiled sends to master, ignoring phase cancellation,
   custom pan callbacks and DSP amplification. A physical incumbent gets a
   relative `Hysteresis` bonus, 10% by default. Lower slot number wins ties.

`Priority` runs on the render owner. Keep it bounded and allocation-free.
Physical voices use normal sampling, inserts, channel DSP and mixing. Virtual
PCM voices skip those operations but advance the same fractional cursor,
tick effects, envelopes and releases. Promotion resumes at the current cursor,
including across loops. The premix slot remains present with silent samples.

For built-in sampler voices, the active PCM frame reader must implement
`CanSkipSamples() bool` and return true. Resident encoded and native PCM do.
`pcm.Stream` stays physical because its reads request and prefetch pages,
even when filter reset is enabled. A custom reader returned by a factory
must opt in itself; a seekable asset alone does not make skipping safe.

Custom seekable voices may implement `render.VirtualSource` by returning their
PCM channel count and voice insert from `VirtualSample()`; zero channels opts
out. A voice can also return false from `CanSkipSamples()` to keep reporting
its layout and insert while requiring physical playback.

Set `ResetAndFadeFrames` to a positive frame count **only** when a lossy
transition is acceptable. This allows demotion of voices whose filters all
support `ResetHistory()` and have no declared tail. The built-in Amiga low-pass
and IT resonant filters support it. Demotion clears their histories; promotion
fades in after channel DSP over the specified frames, using scalar processing
while the fade is active. With zero, filtered voices retain exact continuity.

### Slot ownership and delayed actions

Machines reserve the song's foreground slots followed by the format's
past-note capacity. Slot ownership records and budget scratch are allocated
at setup. Cloning a format voice or changing instruments can still allocate.
Past-note allocation prefers a free slot, then the shortest remaining drain,
then the quietest live note with the lowest slot breaking ties. Reassignment
ends the old lifetime. A new attack on the same foreground object also
changes its generation.

Each used IT past-note slot can retain one stopped background voice until
reuse or machine disposal. The slot stops the old note before copying the
new one. The sampler cursor, filter history, envelope state and deferred key
events remain independent of the foreground voice. No live voice is reused
as scratch. The first use of a slot, a new filter or a private sample reader
can still require storage.

Use the optional `machine.VoiceController` on the render owner. Capture the
handle when scheduling an action, not when delivering it:

```go
voices := player.(machine.VoiceController)
handle, live := voices.VoiceAt(0)
// Later, between ticks on the same machine:
if live {
  applied := voices.ApplyVoiceAction(handle, note.ActionRelease)
  _ = applied
}
```

`VoiceSlots()` is the fixed capacity. A handle is scoped to its machine.
`ApplyVoiceAction` accepts cut, release or fadeout, returning false for stale,
free or unsupported targets. These are owner operations, not concurrent queue
methods. Do not call them from a device thread while the producer is rendering.

### Per-voice tails

Filters can declare `TailFrames() int` or use `filter.WithTail` to give an
existing filter a finite duration. For example, before rendering, use
`voices.SetChannelFilter(0, filter.WithTail(filter.NewAmigaLPF(48000), 64))`
and check the returned error. This replaces that foreground channel's output
filter. Give each channel its own instance. The wrapper uses scalar filtering.

When the source finishes, its insert and channel stages receive silence for
the sum of their declared frame counts. Silence uses the rendered mono, stereo
or quad layout on both scalar and block paths. Channel filter tails do not
require `render.VirtualSource`. The slot retains its panning and
instrument routing without advancing the sample or ticking the note. Once
drained it is free. Reusing the slot for another note ends the old drain.
No filter tails are added to existing songs unless a stage declares one.

At normal song end, use `s.Stereo.Drain()` as shown above; pull rendering
does this automatically. For premix, call `voices.DrainPremix(s)` with the
same sampler until it returns false, checking the error each time. Each true
result delivers a block through `OnGenerate`, with the last master gain, no
row metadata or hardware work, and a possibly shorter final block.

## Parallel rendering

Playback is serial unless you attach a `mixing.VoiceWorkers` pool to the
sampler. Configure it before the first tick or before giving the sampler to
a pull renderer. The count is a ceiling including the caller: four workers
means the caller and up to three active helpers. A count of one starts no
goroutines. For example, to use four workers with space for 96 voices per
batch and 2,048 frames per tick:

```go
workers, err := mixing.NewVoiceWorkers(4, 96, 2048)
if err != nil {
  return err
}
defer workers.Close()
s.Workers = workers
```

Keep one owner for the sampler, pool and machine. Call `Close` on that owner
after rendering stops, including on error. It joins the fixed goroutines.
Do not copy a pool, share it between simultaneous renders or close it from
a callback. Detach it with `s.Workers = nil` between ticks to switch back to
serial playback. The pool does not change the physical voice budget.

All three capacities must be positive and worker count must not exceed batch
capacity. An oversized tick uses the normal serial renderer. More voices than
slots are processed in successive batches, without stealing notes or growing
the job buffers. By default the pool favors throughput. Each batch is sized
by estimated work, capped by the number of eligible voices and the configured
count. A linear mono voice counts as one unit. Stereo shares cursor work;
cubic, eight-tap interpolation, Paula and private inserts increase the cost.
`VoiceJob.Weight` uses half-units, with zero defaulting to linear mono. Batches
below four units or 1,024 weighted frames stay inline. Otherwise the pool
allows one worker per 512 weighted frames. Eight linear mono voices at 160
frames use two workers; at 960 frames they can use all four.

For device playback, call `workers.SetPlaybackQueue(queuedFrames)` before
rendering. Supply a nonblocking `func() int64` returning the number of audio
frames waiting to play, not bytes or buffer count. The machine reads it once
per non-draining tick. The owner times the mix through master processing or
premix normalization, before output callbacks. It tracks the fraction of
each tick's duration used, giving the latest observation one quarter of the
weight in the running average. No per-voice telemetry is required.

An empty queue or a missed deadline permits the full pool on the next mix.
Less than a tick queued, a last tick at 75% of its deadline, or a running
average at 60% raises the limit by one. With at least a tick queued and both
measurements below 25% for four consecutive decisions, the limit drops by
one. At one worker the machine skips batching altogether. These limits never
force a small batch onto helpers. A new machine, a beat seek, a sample-rate
change or another `SetPlaybackQueue` call resets timing. Pass `nil` to restore
throughput scheduling. Change the callback only between renders.

The pool divides consecutive voices by estimated work, leaving enough of
the leading range on the caller to fit the preallocated scratch space.
The caller mixes that range directly into the destination. Only
helper voices need private stereo contributions (eight bytes per frame per
voice). With the example settings that reserves 72 slots instead of 96.
Premix still uses its usual owned or reusable stems.

Workers process independent block-capable resident PCM, including mono,
stereo and quad sampling and private Amiga or IT resonant inserts. They do
not advance the tracker. The owner prepares sample steps, commits cursors
and ticks notes in slot order. It adds each stereo contribution separately
in that same order, including graph sends. Independent voices feeding a
stereo effect can share a batch with dry voices. Only the owner writes the
send buses and runs shared effects. Premix effect sends stay on the owner.
No partial mixes are summed by worker number.

Streaming, unknown readers, OPL2, channel plug-ins and output filters,
promotion fades, virtual notes and effect tails stay on the owner. Tracing,
custom `Stereo.Route` callbacks and disabled block processing select the
serial path for the whole tick. A custom voice must not opt in through
`CanRenderParallel()` unless its block source is independent, its insert
history is private and its sample processing needs no owner callbacks.
Cursor-only virtualization support alone does not opt a voice in.

Measure the music and output rate on the intended machine. Faster offline
export can still cost more total CPU time. For device playback with plenty
of time to fill the buffer, compare against serial rendering. Keep rendering
on the producer side of the pull buffer; workers do not guarantee deadlines.

## Pull rendering

Use `github.com/gotracker/playback/player/pull` when the caller chooses the
frame count. The existing `Tick`, `Advance` and `Render` APIs are unchanged.
Give `pull.New` exclusive use of the player and a direct stereo sampler with
positive sample rate and nil `OnGenerate` and `OnStereo`. Do not separately
tick the player, mutate the sampler, or use its scratch as the destination.

```go
s := sampler.NewSampler(48000, 2, 1, nil)
s.Stereo = &mixing.StereoMixer{Frames: make([]mixing.StereoFrame, 0, 2048)}
renderer, err := pull.New(player, s)
if err != nil {
    return err
}
dst := make([]mixing.StereoFrame, 512)
n, err := renderer.Render(dst)
```

`Render` fills any length of caller-owned stereo frames synchronously. It
caches the unread portion of one mastered tick and does not start the next
tick until needed. A zero-length request does nothing. The player can be
ahead of the output cursor within a tick. Effects, envelopes and hardware
still advance once per tracker tick. Rendering a fresh tick can allocate or
take longer than a short device deadline.

Use `dst[:n]` even on error. A short result has a silent suffix. The original
`song.ErrStopSong` or source error is retained; a successful tick producing
no frames stops with `io.ErrNoProgress`. On normal song end, both `Render`
and the ring producer automatically drain graph tails through host automation
before returning the stop. Other source errors do not drain. If a request ends
exactly at the final frame, the next nonempty request discovers the stop.

### Device callbacks

For a nonblocking device reader, give the renderer to a ring **instead** of
calling `Render`. The host owns scheduling; the package starts no goroutines.

```go
const capacity = 4096
ring, err := pull.NewBuffer(renderer, capacity)
if err != nil {
    return err
}
produced, fillErr := ring.Fill(2048)
```

- One producer calls `Fill(frames)`, including the initial prefill. It may
  request up to `capacity - ring.Buffered()` frames. A negative or oversized
  request returns `pull.ErrOverflow` without consuming audio. The ring never
  overwrites unread frames. A second ring, direct render after transfer, or
  overlapping producer call returns `pull.ErrInUse`.
- One device consumer calls `n, err := ring.Read(dst)`. It only copies already
  published frames and clears any shortfall. `pull.ErrUnderrun` means the
  missing suffix was silenced without consuming future audio. Resume filling;
  neither the song nor the automation clock advances for the inserted silence.
- `Fill` publishes any valid prefix even on error. Stop producing on a source
  error, but continue reading until the consumer receives the terminal error
  after draining the last frames. Both counts are in stereo frames, not bytes.
  The producer publishes the count and terminal flag together.
- Size the ring for the largest callback and expected scheduling delay. Lead
  in seconds is `ring.Buffered() / sampleRate` using floating-point division.
  At 48 kHz, 2,048 queued frames add 42.67 ms before device latency. More lead
  tolerates longer producer stalls but delays live changes.

### Host automation

`Schedule` and `Frame` may be called concurrently with playback. A command
uses an absolute zero-based output frame, not a tick or a device timestamp.
For example, queue a 5 ms fade starting at frame 24,000 before rendering at
48 kHz:

```go
err := renderer.Schedule(pull.Command{
    Frame: 24000, Parameter: pull.Gain, Value: 0, RampFrames: 240,
})
```

`Gain` is a nonnegative linear multiplier (default 1). `Balance` ranges from
-1 (left only) through 0 (unchanged) to 1 (right only), attenuating the
opposite side. Nonfinite values, unknown parameters and out-of-range values
return `pull.ErrInvalidCommand`. Zero ramp frames means an immediate change.
Otherwise the first step is on the command frame and the last of the requested
frames reaches the target. A new ramp starts from the current value of that
parameter. These controls run after tracker master gain and never smooth
tracker events.

The preallocated queue accepts up to `pull.CommandCapacity` (64) outstanding
commands, including future events. A full queue rejects the new command with
`pull.ErrQueueFull`. Commands run in frame order, then submission order for
ties. After a terminal error, scheduling returns that error.

`renderer.Frame()` counts frames rendered for the host, including queued
audio. The owner checks incoming commands before each chunk of at most
`pull.BlockFrames` (128) frames and splits at scheduled commands, tick ends
and request ends. Schedule ahead for exact timing. A late command, including
one submitted during an already running chunk, takes effect at the next
available boundary; it cannot change previously rendered audio.

## How it works

For V stereo pairs the complete routing matrix is 2 by 2V. Process it as V
blocks of 2 by 2 gains. For each active voice, compute the gains once per tick
and add that voice directly into the same interleaved output. Diagonal blocks
take two multiplies per frame for routing, full blocks take four.

Block processing is on by default for both direct stereo and premix callbacks.
To force scalar rendering, set `s.Stereo.DisableBlockVoices = true` for direct
stereo or `s.Mixer().DisableBlockVoices = true` for premix before playback.
In the GoTracker CLI, use `--disable-block-voices`. This setting is independent
of sample preconversion.

MOD/S3M, XM and IT PCM voices can use mono, stereo or quad input. The mixer
reuses 128-frame float32 lanes: one mono lane (512 bytes) plus two or four
lanes allocated on demand for multichannel voices. The final block may be
shorter. Each block passes through sampler gain, voice gain, voice filter,
channel plug-in, channel global gain and output filter. Amiga low-pass and
IT resonant filters keep independent histories per lane, shared with scalar
calls. Unsupported layouts, readers, loops or effects cause the entire voice
to use scalar rendering for that tick, before any audio state advances.

Direct stereo averages front and rear on each side of a quad source before
centering, width and routing. Premix keeps the original panner and supports
mono, stereo and quad outputs. Quad lane order is front left, front right,
rear left, rear right.

The loader retains original PCM by default. Signed and unsigned 8-bit or
little-endian 16-bit interleaved samples can be read directly. For predecoded samples,
include `feature.UseNativeSampleFormat(true)` in `format.Load(filename, features...)`.
The loader stores four bytes per channel per frame. Caller-supplied matrices
from `pcm.NewSampleNative` still use the scalar reader. Both scalar and block
playback leave the built-in sample's `Tell()` unchanged. Use the voice's
`GetPos()` for playback position.

The built-in panner applies separation to both the centered signal and the
final gains. Keep these stages in order to preserve rounding and small-value
suppression. Accumulate foreground voices, past notes, then hardware, with
no clipping between voices. Apply master volume after hardware adjustments.
The PCM writer uses the same integer conversion as the existing formatters.

## Interpolation

Linear interpolation remains the default. For four-point Catmull-Rom cubic
interpolation, set `us.CubicInterpolation = true` after resetting or converting
the machine's `settings.UserSettings` and before `machine.NewMachine(data, us)`.
In GoTracker use `play --cubic-interpolation`. Standalone PCM samplers can set
`component.SamplerSettings.CubicInterpolation` directly.

Both modes work with scalar and block rendering. Cubic uses the first sample
for the missing previous tap at the beginning, maps taps through the active
sustain or whole-sample loop, and follows the normal fade at the end. It costs
more reads and can overshoot peaks. It is not a band-limited downsampler.

## Sharing samples

Treat the slices passed to `pcm.NewSample` and `pcm.NewSampleNative` as
read-only for the lifetime of the asset. All encoded formats, native matrices
and packed native samples support concurrent indexed reads. `pcm.ConvertTo`
and `pcm.DecodeNative` read from frame zero without consuming the source.
The sequential `Seek`, `Tell`, `Read` cursor still has a single owner.

Each sampler owns its position, key and loop state. A past-note clone starts
at the same position and can then seek, release or retrigger independently.
Sample payloads and loop definitions are shared. Custom loop definitions must
be immutable and reentrant. Use separate voices for concurrent rendering;
do not mutate a voice while rendering or cloning that same voice.

For custom `pcm.Sample` implementations, keep the metadata stable and safe
to read concurrently. `pcm.NewFrameReader` selects the following in order:

1. A `pcm.FrameReaderFactory` returns a private reader for each setup, clone
  and conversion. Make the factory safe to call concurrently. The reader
  must accept arbitrary absolute frame indices, including backward jumps.
  The asset owner manages external resources; readers have no close hook.
2. If there is no factory or it returns nil, a `pcm.FrameReader` on the
  asset is shared. Its `ReadFrame` must be safe for concurrent use and
  return one complete matrix with the declared channel count.
3. For sequential-only samples, playback serializes `Tell`, `Seek`, `Read`
  and cursor restoration under one lock shared by all legacy adapters.
  Do not reenter this fallback or call the underlying cursor directly during
  playback. This compatibility path can block; use streams for slow sources.

## Streaming samples

Streaming is opt-in. The tracker loaders still load samples as before. Set up
the source outside the audio callback. For example, given a caller-owned
`io.ReaderAt` containing interleaved signed stereo PCM, a frame count and an
`instrument.PCM` named `inst`:

```go
cfg := pcm.StreamConfig{PageFrames: 4096, Pages: 4}
stream, err := pcm.NewPCMStream(src, frames, 2, pcm.SampleDataFormat16BitLESigned, cfg)
if err != nil {
   return err
}
defer stream.Close()
if err := stream.Prime(ctx, 0); err != nil {
   return err
}
inst.Sample = stream
// Run playback and finish all users of inst before returning.
```

For FLAC, import `github.com/gotracker/playback/voice/pcm/flac` and use
`stream, rate, err := flac.NewStream(src, 0, cfg)`. Use the returned sample
rate for the instrument. Pass an explicit frame count if the FLAC header does
not supply one. Header inspection happens during setup. A worker decodes
audio and restarts from the beginning for seeks before its current codec
block. This avoids a file-sized seek index but can make backward seeks slow.

`pcm.NewStream` accepts a custom `pcm.PageDecoder` instead. A single worker
per stream calls it with an absolute first frame and a borrowed slice. Fill
every matrix, including its channel count, before returning. Do not retain
the slice. Honor context cancellation. `Close` waits for the worker, so a
blocking `ReadAt` must return before shutdown can finish. Close the stream
after the last voice finishes, then close the caller-owned source.

The zero configuration defaults to four 4096-frame pages. Allow at least
two pages and size the cache for the active playheads and interpolation
taps. The worker uses one spare page, a bounded request queue and either
one raw input page or codec working storage. `Prime(ctx, index)` waits for
the containing page off the audio thread; it does not pin the page. `Seek`
only moves the sequential cursor. `Base64()` returns an empty string.

Streaming uses scalar indexed playback. `ReadFrame` never waits for decoding
or I/O. A miss returns channel-shaped silence and `pcm.ErrUnderrun` and
increments `Underruns()` per missed read, not per output frame. A full queue
drops the request; later reads retry. If any required tap is unavailable,
the sampler emits silence for that frame and playback time advances normally.
Sequential `Read` advances only on success. Decoder errors are terminal and
reported by `Prime` and `ReadFrame`; closing a healthy stream returns
`io.ErrClosedPipe` on subsequent valid reads.

## Extending block playback

Implement `MonoVoice.PrepareMonoVoice` to supply a `MonoSource` and a
`MonoStage`. A `MonoChannel` supplies the channel stage. Preparation and
`SupportsMono` must not advance any source or effect state. Return false to
decline a tick. `RenderMono` must overwrite the entire borrowed block and
return the next logical cursor. A `MonoEffect` processes the samples in place
and shares its state with its scalar `Filter` method. Never retain the block
or reuse a stateful effect instance in multiple stages.

For stereo or quad, implement `BlockVoice.PrepareBlockVoice` and return a
`BlockStage` and a `StereoSource` or `QuadSource`. `BlockChannels` must report
2 or 4 respectively, or 0 to decline. Implement `GetSample` for fallback.
The output's `BlockChannel` prepares the channel stage. `BlockEffect.ProcessChannel`
must operate independently on each lane. The preparation rules above also
apply to these methods. Overwrite all equal-length slices from the same
starting position and return one next position, advancing once per frame.

## Synthesis

`github.com/gotracker/playback/voice/synth` provides sources for `MixVoice`
and `MixBlocks`. `NewWavetable` copies one nonempty cycle per lane and
linearly interpolates across the wrap. Pass one, two or four tables.
`NewProcedural` accepts a channel count and a function of lane and cursor.
For repeatable playback, derive samples from the supplied cursor: `Pos` counts
cycles and `Frac` is phase within a cycle. Pass the returned cursor to the
next call. Change pitch by changing the step in cycles per output frame.

```go
tone, err := synth.NewWavetable([]volume.Volume{0, 1, 0, -1})
if err != nil {
  return err
}
channel := &render.Channel[period.Amiga]{GlobalVolume: 0.25}
var bus mixing.StereoMixer
var pos sampling.Pos
bus.Begin(960, 1)
pos = bus.MixVoice(0, panning.CenterAhead, tone, channel, pos, 440.0/48000)
```

For a procedural sine, replace the constructor with:

```go
tone, err := synth.NewProcedural(1, func(channel int, pos sampling.Pos) volume.Volume {
  return volume.Volume(math.Sin(2 * math.Pi * float64(pos.Frac)))
})
```

## Reusable premix

Use `OnGenerate` for separate stems, custom panning, mono or quad output.
By default each call receives an independent premix that can be retained.
Set `ReusePremix` before playback to borrow the machine's storage instead.
Consume it synchronously: the result, row pointer, channel lists, panners
and sample buffers can all be reused on the next render by that machine,
even with a different sampler. Copy anything needed later. Do not render
recursively from a callback.

The following example keeps a stereo mix and encoded PCM in caller-owned
storage. Read `pcm` after `player.Tick(s)` succeeds, before the next tick.

```go
var mixed mixing.MixBuffer
var pcm []byte
formatter := sampling.GetFormatter(sampling.Format16BitLESigned)
s := sampler.NewSampler(48000, 2, 1, func(data *output.PremixData) {
  mixed.Flatten(data.SamplesLen, data.Data)
  pcm = mixed.AppendPCM(pcm[:0], 2, data.MixerVolume, formatter)
})
s.ReusePremix = true
```

`MixBuffer.Flatten` clears the destination, honors `Flush`, and accumulates
the channels in order. Use a separate destination from the source stems.
For planar integers, use `mixed.WriteInts(planes, bits, data.MixerVolume)`
with one slice of `data.SamplesLen` elements per output channel. Scratch and
output slices grow on demand and retain capacity. The built-in panners reuse
their matrices; custom panners and callbacks control their own allocations.

## Ownership and limits

- Use one mixer per playback stream. Frames are borrowed until the next render.
  Copy or rotate buffers before handing audio to an asynchronous consumer.
- A stereo frame takes eight bytes. Reserve eight bytes per maximum tick frame
  plus four for PCM16 if needed. The example reserves 2,048 frames. Larger
  ticks grow the slices. The mixer retains the largest capacity.
- `Stereo.Route` runs once per mixed software voice or tail in slot order.
  Physical voices with a zero route still advance samples and filters.
  Virtual voices skip routing. Past-note slots can be reassigned.
- For row metadata with direct stereo, set `s.OnStereo` to a function taking
  `(render.RowRender, *mixing.StereoMixer)` and leave `s.OnGenerate` nil.
  It runs once after hardware and master gain. Row text is present on tick
  zero only. Hardware bypasses `Route` and uses separate reusable scratch.
- Built-in rows expose `PlaybackChannel` for synchronous, read-only decoding.
  Do not retain or modify the borrowed cell. `song.ForEachRowChannel` still
  yields values for these rows. A display snapshot owns copies of the visible
  cells and remains valid after the pattern or mute settings change.
- The GoTracker CLI swaps the mastered stereo frames into an output slot.
  Mono and quad borrow stems and flatten once into the slot. `--num-buffers`
  bounds outstanding slots (minimum one). Each device keeps its slot until
  it has copied, written or finished playing the audio. Row snapshots can
  outlive the audio slot. `--disable-block-voices` changes voice processing,
  not the output mode or the ownership rules.

## Render telemetry

Telemetry is optional. Attach one zero-valued collector to the active mixer
before rendering. For direct stereo:

```go
var stats mixing.Telemetry
s.Stereo.Telemetry = &stats
```

For premix, use `s.Mixer().Telemetry = &stats` instead. A collector has the
same single owner as its mixer. Inspect or reset it between renders, never
from a concurrent reader. For example, after playback:

```go
output := stats.OutputBlocks.Summary()
voices := stats.VoiceBlocks.Summary()
fmt.Println(stats.OutputBlocks.Count(), output.Median, output.P99, output.Max)
fmt.Println(stats.VoiceBlocks.Count(), voices.Median, voices.P99, voices.Max)
```

Each `Count()` is cumulative. `Summary()` sorts a copy of the latest 1024
durations, returning the median, nearest-rank p99 and maximum of that window.
An empty window returns zeros. Read summaries outside the audio callback.
Recording uses fixed arrays and no per-block allocations. Per-voice timing
requires telemetry. Live worker feedback independently times one mix per tick.

- `OutputBlocks` times a successful machine render from frame preparation
  through software voices, hardware and final mix preparation. One output
  block is a tracker tick. It excludes sequencing, the user's callbacks,
  premix flattening in the consumer, PCM encoding and device I/O.
- `VoiceBlocks` times individual mono, stereo or quad chunks of up to 128
  frames, including gain, effects and routing. A multichannel chunk counts
  once. Scalar work contributes only to the output timing.
- `WorkerVoices` counts all voice jobs completed by the pool, including
  caller-only batches. `BackgroundVoices` counts the subset run by helpers.
  Ticks that bypass the pool entirely increment neither counter.
  Worker block timings merge in slot order. Their durations can overlap;
  use `OutputBlocks` for render latency including dispatch and reduction.
- `Voices` counts one render state per software slot: `Physical`, `Virtual`,
  `Draining` (effect tail only), or `Free`. `Foreground` and `PastNotes`
  count ownership of live notes independently, and `Fading` is the subset
  with tracker fadeout active. Do not add these overlapping counts to the
  render states. `VoiceSteals` counts forced replacement of live or draining
  past-note slots, not demotions. Hardware synthesis is separate.
- `Fallbacks` counts one final decline per voice, not intermediate mono
  probes. Index it with `mixing.FallbackDisabled`, `FallbackOutput` (layout
  or panner), `FallbackVoice` or `FallbackChannel` (missing interface),
  `FallbackVoiceStage` or `FallbackChannelStage` (declined preparation), or
  `FallbackSource` (unsupported reader, loop or source layout).
- `BufferGrowth` counts creation or growth of reusable output, mixer scratch,
  slot storage, sample and hardware buffers. It is not a heap allocation
  count. `Underruns` counts missing PCM reads by these voices, including
  interpolation taps, not unrelated reads on a shared asset or device stalls.

## Reproduce

Run from the module root using the repository's Go toolchain. The full
comparison checks owned and borrowed block premix, direct scalar, block PCM
and block native output against scalar premix with the original PCM writer
for the included MOD at separations 0, 0.5 and 1.
`BenchmarkMODStereo` includes sequencing, filters, mixing and PCM16 conversion,
excluding file load and device I/O. A fixed iteration count gives each run the
same music. `BenchmarkPCMLayouts` isolates one filtered voice with reused
destination buffers at 128, 129 and 960 frames. It excludes per-tick buffer
creation, flattening and PCM conversion. `BenchmarkPremixBuffers` measures
render storage after warm-up without sequencing or device I/O. Its OPL2
case measures buffer management without chip emulation.

`TestStereoCorpus` compares direct scalar, block and alternating ticks at
8 kHz, widths 1 and 0.5. It checks floating-point frames, PCM16, position
and termination. It uses the bundled MOD and runs up to 64 ticks by default.
Set `GOTRACKER_TEST_FULL_CORPUS=1` to play each selected song to completion.
Neither mode requires another checkout.

To add the extended corpus, set `GOTRACKER_TEST_CORPUS_DIR` to the absolute
path of a directory containing `zeta_force_level_2.xm`, `adlib.s3m`,
`RetrigAfterNoteCut.s3m` and `fq-hypno.it`. All four files are required
when this option is set.

`TestITStereoStress` always runs a complete generated
stereo IT song and requires no external samples. `BenchmarkITStress` measures
sequencing and direct stereo rendering with telemetry at 48 kHz, excluding
song construction, PCM conversion and device I/O. One pattern is 256 ticks.
`BenchmarkITRenderLoads` compares inline (`Workers0`) and throughput pools
(`Workers2`, `Workers4`, `Workers6`) at 48 kHz, with `Short` cases at 8 kHz.
`Buffered4` and `Empty4` use a four-worker ceiling with three ticks queued or
an empty queue, respectively. The channel count in a workload name does not
include overlapping past notes.

`TestITSteadyTickAllocations` checks warmed ticks between row changes with
filtered IT voices, both inline and with helper capacity available.
`TestITBackgroundReuse` checks repeated replacement of a stopped IT voice
with resident PCM and a private resonant filter. Both operations should take
zero heap allocations after warm-up. This does not apply to whole songs:
row snapshots, instructions, new instruments and buffer growth can allocate.
Use `-benchmem` on the render loads to include row and note transitions.

```sh
export CGO_ENABLED=0
go test ./...
go test ./player/pull ./internal/examples/fileload -run '^Test(CommandLatency|PullPlayback)$' -count=1 -v
go test ./internal/examples/fileload -run '^$' -bench '^BenchmarkPullCallbacks$' -benchtime=1024x -benchmem
go test ./player/pull -run '^$' -bench '^BenchmarkBufferedRead$' -benchtime=500000x -benchmem
GOTRACKER_TEST_FULL_MOD=1 go test ./internal/examples/fileload -run '^TestMODStereo$' -count=1 -v
GOTRACKER_TEST_FULL_CORPUS=1 go test ./internal/examples/fileload -run '^Test(StereoCorpus|ITStereoStress)$' -count=1 -v
go test ./internal/examples/fileload -run '^$' -bench '^BenchmarkITStress$' -benchtime=256x -benchmem -count=1
go test ./internal/examples/fileload -run '^TestITVoiceBudget$' -bench '^BenchmarkITVoiceBudget$' -benchtime=3x -benchmem -count=3
go test ./internal/examples/fileload -run '^Test(ITWorkers|ITWorkerCost|ITLiveWorkers|ITWorkerSends|WorkerBusReduction|WorkerPremix)$' -bench '^BenchmarkITRenderLoads$' -benchtime=1024x -benchmem -count=3
go test ./internal/examples/fileload -run '^$' -bench BenchmarkMODStereo -cpu=1 -benchtime=4077x -benchmem -count=3
go test ./player/machine -run '^TestPremixReuse$' -bench BenchmarkPremixBuffers -cpu=1 -benchtime=100x -benchmem -v
go test ./format/s3m/voice -run '^$' -bench BenchmarkPolyphony -cpu=1 -benchmem
go test ./format/s3m/voice -run '^$' -bench BenchmarkPCMLayouts -cpu=1 -benchmem
go test ./mixing -run '^$' -bench BenchmarkStereoBus -cpu=1 -benchmem
```
