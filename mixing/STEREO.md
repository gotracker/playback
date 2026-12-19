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
take two multiplies per frame for routing, full blocks take four. Scalar
left and right returns and a local slice keep the inner loop small. The
sampler and channel filter still execute once per input frame.

The built-in panner applies separation to both the centered signal and the
final gains. Keep these stages in order to preserve rounding and small-value
suppression. Accumulate actual voices, virtual voices, then hardware, with
no clipping between voices. Apply master volume after hardware adjustments.
The PCM writer uses the same integer conversion as the existing formatters.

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
comparison checks the included MOD at separations 0, 0.5 and 1. The benchmark
includes sequencing, filters, mixing and PCM16 conversion, excluding file
load and device I/O. A fixed iteration count gives each run the same music.

```sh
export CGO_ENABLED=0
go test ./...
GOTRACKER_TEST_FULL_MOD=1 go test ./internal/examples/fileload -run '^TestMODStereo$' -count=1 -v
go test ./internal/examples/fileload -run '^$' -bench BenchmarkMODStereo -cpu=1 -benchtime=4077x -benchmem -count=3
go test ./mixing -run '^$' -bench BenchmarkStereoBus -cpu=1 -benchmem
```
