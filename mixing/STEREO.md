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

Eligible mono MOD/S3M, XM and IT
voices share one 128-frame (512-byte) scratch array per mixer. Each block
passes through sampler gain, voice gain, voice filter, channel plug-in,
channel global gain and output filter before stereo routing. The Amiga low-pass
and IT resonant filters share history between block and scalar calls. Stereo
instruments, custom readers, unsupported loops and filters without block
support use scalar rendering for the entire tick.

The loader retains original PCM by default. Signed and unsigned 8-bit or
little-endian 16-bit mono samples can be read directly. For predecoded samples,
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

## Extending block playback

Implement `MonoVoice.PrepareMonoVoice` to supply a `MonoSource` and a
`MonoStage`. A `MonoChannel` supplies the channel stage. Preparation and
`SupportsMono` must not advance any source or effect state. Return false to
decline a tick. `RenderMono` must overwrite the entire borrowed block and
return the next logical cursor. A `MonoEffect` processes the samples in place
and shares its state with its scalar `Filter` method. Never retain the block
or reuse a stateful effect instance in multiple stages.

## Ownership and limits

- Use one mixer per playback stream. Frames are borrowed until the next render.
  Copy or rotate buffers before handing audio to an asynchronous consumer.
- A stereo frame takes eight bytes. Reserve eight bytes per maximum tick frame
  plus four for PCM16 if needed. The example reserves 2,048 frames. Larger
  ticks grow the slices. The mixer retains the largest capacity.
- The callback runs once per active software voice, in slot order. A virtual
  slot can be reassigned. A zero route still advances samples and filters.
- This path uses built-in stereo pan math. Use the original premix callback
  for separate stems, row metadata, a replacement panner, mono or quad output.
  Hardware synths still produce their own premix buffers and bypass Route.
- For more outputs, keep one stereo pair or mono lane per destination bus.
  Prepare a flat list of nonzero sends per source. Render a source once and
  fan it out to each send, advancing the sample and filter only once. For
  several destinations, benchmark a short reusable source block against
  an inner loop over sends. Preserve the single-bus fast path.

## Reproduce

Run from the module root using the repository's Go toolchain. The full
comparison checks default premix, direct scalar, block PCM and block native
output against scalar premix for the included MOD at separations 0, 0.5 and 1.
The benchmark
includes sequencing, filters, mixing and PCM16 conversion, excluding file
load and device I/O. A fixed iteration count gives each run the same music.

```sh
export CGO_ENABLED=0
go test ./...
GOTRACKER_TEST_FULL_MOD=1 go test ./internal/examples/fileload -run '^TestMODStereo$' -count=1 -v
go test ./internal/examples/fileload -run '^$' -bench BenchmarkMODStereo -cpu=1 -benchtime=4077x -benchmem -count=3
go test ./format/s3m/voice -run '^$' -bench BenchmarkPolyphony -cpu=1 -benchmem
go test ./mixing -run '^$' -bench BenchmarkStereoBus -cpu=1 -benchmem
```
