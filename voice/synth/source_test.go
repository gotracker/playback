package synth_test

import (
	"math"
	"slices"
	"testing"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/voice/synth"
)

func TestWavetableWrap(t *testing.T) {
	table := []volume.Volume{0, 1, 0, -1}
	source, err := synth.NewWavetable(table)
	if err != nil {
		t.Fatal(err)
	}

	clear(table)
	var dst [5]volume.Volume
	next := source.RenderMono(dst[:], sampling.Pos{Frac: 0.875}, 0.125)
	if dst != [5]volume.Volume{-0.5, 0, 0.5, 1, 0.5} || next != (sampling.Pos{Pos: 1, Frac: 0.5}) {
		t.Fatalf("wrap: %v, next %v",
			dst,
			next)
	}
}

func TestWavetableNegativePhase(t *testing.T) {
	source, err := synth.NewWavetable([]volume.Volume{1, 0, -1, 0})
	if err != nil {
		t.Fatal(err)
	}

	var pos sampling.Pos
	pos.Add(-1e-20)
	if got := source.GetSample(pos).Get(0); got != 1 {
		t.Fatalf("rounded phase: got %v, want first sample",
			got)
	}

	var dst [3]volume.Volume
	next := source.RenderMono(dst[:], pos, -0.125)
	if dst != [3]volume.Volume{1, 0.5, 0} || next != (sampling.Pos{Pos: -1, Frac: 0.625}) {
		t.Fatalf("reverse wrap: %v, next %v",
			dst,
			next)
	}
}

func TestSynthesisMixers(t *testing.T) {
	waves := [][]volume.Volume{{1, 0, -1}, {0, 0.5}, {-0.75}, {0, -1, 0, 1}}
	for _, channels := range []int{1, 2, 4} {
		table, err := synth.NewWavetable(waves[:channels]...)
		if err != nil {
			t.Fatal(err)
		}
		osc, err := synth.NewProcedural(channels, func(channel int, pos sampling.Pos) volume.Volume {
			phase := float64(pos.Frac) + float64(channel)/4
			return volume.Volume(math.Sin(2*math.Pi*phase)) / volume.Volume(pos.Pos+1)
		})
		if err != nil {
			t.Fatal(err)
		}

		for _, source := range []*synth.Source{table, osc} {
			out := &render.Channel[period.Amiga]{GlobalVolume: 0.75}
			mix := mixing.Mixer{Channels: channels}
			pan := mixing.GetPanMixer(channels).GetMixingMatrix(panning.CenterAhead, 1)
			var block mixing.StereoMixer
			scalar := mixing.StereoMixer{DisableBlockVoices: true}
			pos := sampling.Pos{Pos: 3, Frac: 0.875}
			for tick, size := range []int{0, 1, 128, 129, 257} {
				step := float32(tick) * 220 / 48000
				dst := mix.NewMixBuffer(size)
				next, ok := mix.MixBlocks(dst, pan, source, out, pos, step)
				if !ok {
					t.Fatalf("declined %d channels",
						channels)
				}

				block.Begin(size, 0.65)
				scalar.Begin(size, 0.65)
				got := block.MixVoice(0, panning.CenterAhead, source, out, pos, step)
				want := scalar.MixVoice(0, panning.CenterAhead, source, out, pos, step)
				if got != want || next != want || !slices.Equal(block.Frames, scalar.Frames) {
					t.Fatalf("direct or position mismatch: channels %d tick %d",
						channels,
						tick)
				}

				for idx := range dst {
					if dst[idx] != pan.ApplyToMatrix(out.ApplyFilter(source.GetSample(pos)).Apply(1)) {
						t.Fatalf("premix mismatch: channels %d frame %d",
							channels,
							idx)
					}

					pos.Add(step)
				}
			}
			if allocs := testing.AllocsPerRun(50, func() {
				block.Begin(129, 1)
				pos = block.MixVoice(0, panning.CenterAhead, source, out, pos, 440.0/48000)
			}); allocs != 0 {
				t.Fatalf("warmed synth allocated %g objects", allocs)
			}
		}
	}
}

func TestInvalidSynth(t *testing.T) {
	if _, err := synth.NewWavetable(nil); err == nil {
		t.Fatal("accepted empty wave")
	}

	if _, err := synth.NewProcedural(1, nil); err == nil {
		t.Fatal("accepted missing generator")
	}

	for _, channels := range []int{0, 3, 5} {
		if _, err := synth.NewWavetable(make([][]volume.Volume, channels)...); err == nil {
			t.Fatalf("accepted %d channels",
				channels)
		}
	}
}
