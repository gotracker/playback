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
from `pcm.NewSampleNative` still use the scalar reader. Indexed block reads
leave the sample's `Tell()` unchanged; use the voice's `GetPos()` instead.
Serialize access to shared samples since scalar fallback can move the reader.

The built-in panner applies separation to both the centered signal and the
final gains. Keep these stages in order to preserve rounding and small-value
suppression. Accumulate actual voices, virtual voices, then hardware, with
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
- `Stereo.Route` runs once per active software voice, in slot order. A virtual
  slot can be reassigned. A zero route still advances samples and filters.
- For row metadata with direct stereo, set `s.OnStereo` to a function taking
  `(render.RowRender, *mixing.StereoMixer)` and leave `s.OnGenerate` nil.
  It runs once after hardware and master gain. Row text is present on tick
  zero only. Hardware bypasses `Route` and uses separate reusable scratch.
- The GoTracker CLI swaps the mastered stereo frames into an output slot.
  Mono and quad borrow stems and flatten once into the slot. `--num-buffers`
  bounds outstanding slots (minimum one). Each device keeps its slot until
  it has copied, written or finished playing the audio. Row snapshots can
  outlive the audio slot. `--disable-block-voices` changes voice processing,
  not the output mode or the ownership rules.
- For more outputs, keep one stereo pair or mono lane per destination bus.
  Prepare a flat list of nonzero sends per source. Render a source once and
  fan it out to each send, advancing the sample and filter only once. For
  several destinations, benchmark a short reusable source block against
  an inner loop over sends. Preserve the single-bus fast path.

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

```sh
export CGO_ENABLED=0
go test ./...
GOTRACKER_TEST_FULL_MOD=1 go test ./internal/examples/fileload -run '^TestMODStereo$' -count=1 -v
go test ./internal/examples/fileload -run '^$' -bench BenchmarkMODStereo -cpu=1 -benchtime=4077x -benchmem -count=3
go test ./player/machine -run '^TestPremixReuse$' -bench BenchmarkPremixBuffers -cpu=1 -benchtime=100x -benchmem -v
go test ./format/s3m/voice -run '^$' -bench BenchmarkPolyphony -cpu=1 -benchmem
go test ./format/s3m/voice -run '^$' -bench BenchmarkPCMLayouts -cpu=1 -benchmem
go test ./mixing -run '^$' -bench BenchmarkStereoBus -cpu=1 -benchmem
```
