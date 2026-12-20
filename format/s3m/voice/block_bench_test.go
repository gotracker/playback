package voice

import (
	"fmt"
	"slices"
	"testing"

	"github.com/gotracker/playback/filter"
	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/voice/loop"
	"github.com/gotracker/playback/voice/mixer"
	"github.com/gotracker/playback/voice/pcm"
)

func newBlockVoice(t testing.TB, channels int) (s3mTestVoice, pcm.Sample, *render.Channel[period.Amiga]) {
	t.Helper()
	raw := make([]byte, 4096*channels)
	for idx := range raw {
		raw[idx] = byte(13*idx + idx/5)
	}

	sample := pcm.NewSample(raw, 4096, channels, pcm.SampleDataFormat8BitSigned)
	inst := makeS3MInstrument()
	inst.Inst = &instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]{
		Sample:      sample,
		Loop:        &loop.Normal{Settings: loop.Settings{Begin: 120, End: 4090}},
		SustainLoop: &loop.Disabled{},
	}

	voice := makeS3MVoice()
	if err := voice.Setup(&inst); err != nil {
		t.Fatal(err)
	}

	voice.Attack()
	return voice, sample, &render.Channel[period.Amiga]{GlobalVolume: 0.91, OutputFilter: filter.NewAmigaLPF(48000)}
}

func TestPCMBlockLayouts(t *testing.T) {
	for _, channels := range []int{1, 2, 4} {
		for _, outputs := range []int{1, 2, 4} {
			voice, sample, out := newBlockVoice(t, channels)
			ref, _, refOut := newBlockVoice(t, channels)
			stream := &mixer.Output{Input: ref, Output: refOut}
			mix := mixing.Mixer{Channels: outputs}
			pan := mixing.GetPanMixer(outputs).GetMixingMatrix(panning.CenterAhead, 0.5)
			pos := sampling.Pos{Pos: 4088, Frac: 0.25}
			for _, size := range []int{0, 1, 127, 128, 129, 513} {
				dst := mix.NewMixBuffer(size)
				next, ok := mix.MixBlocks(dst, pan, voice, out, pos, 0.7)
				if !ok || sample.Tell() != 0 {
					t.Fatalf("%d -> %d premix did not use indexed blocks",
						channels,
						outputs)
				}
				want := mix.NewMixBuffer(size)
				sampler := sampling.NewSampler(stream, pos, 0.7)
				want.MixInSample(mixing.SampleMixIn{Sample: sampler, StaticVol: 1, PanMatrix: pan, MixLen: size})
				pos = sampler.GetPosition()
				if next != pos || !slices.Equal(dst, want) {
					t.Fatalf("%d -> %d premix mismatch at size %d, cursor %v vs %v",
						channels,
						outputs,
						size,
						next,
						pos)
				}
			}
		}

		voice, sample, out := newBlockVoice(t, channels)
		ref, _, refOut := newBlockVoice(t, channels)
		var block mixing.StereoMixer
		scalar := mixing.StereoMixer{DisableBlockVoices: true}
		pos := sampling.Pos{Pos: 4088, Frac: 0.25}
		for _, width := range []float32{0, 0.5, 1} {
			block.Begin(513, width)
			scalar.Begin(513, width)
			next := block.MixVoice(0, panning.CenterAhead, voice, out, pos, 0.7)
			pos = scalar.MixVoice(0, panning.CenterAhead, ref, refOut, pos, 0.7)
			if next != pos || sample.Tell() != 0 || !slices.Equal(block.Frames, scalar.Frames) {
				t.Fatalf("%d channels: direct stereo mismatch at width %g",
					channels,
					width)
			}

			if block.Frames[0] == (mixing.StereoFrame{}) {
				t.Fatal("unexpected silence")
			}
		}
	}
}

func layoutRenderer(t testing.TB, channels, outputs, frames int, blocks bool) func() {
	t.Helper()
	voice, _, out := newBlockVoice(t, channels)
	pos := sampling.Pos{Pos: 4088, Frac: 0.25}
	if outputs == 0 {
		bus := mixing.StereoMixer{DisableBlockVoices: !blocks}
		return func() {
			bus.Begin(frames, 0.5)
			pos = bus.MixVoice(0, panning.CenterAhead, voice, out, pos, 0.7)
		}
	}

	mix := mixing.Mixer{Channels: outputs, DisableBlockVoices: !blocks}
	pan := mixing.GetPanMixer(outputs).GetMixingMatrix(panning.CenterAhead, 0.5)
	dst := mix.NewMixBuffer(frames)
	stream := &mixer.Output{Input: voice, Output: out}
	return func() {
		clear(dst)
		next, ok := mix.MixBlocks(dst, pan, voice, out, pos, 0.7)
		if ok != blocks {
			t.Fatal("unexpected premix path")
		}

		if !ok {
			sampler := sampling.NewSampler(stream, pos, 0.7)
			dst.MixInSample(mixing.SampleMixIn{
				Sample:    sampler,
				StaticVol: 1,
				PanMatrix: pan,
				MixLen:    frames,
			})
			next = sampler.GetPosition()
		}

		pos = next
	}
}

func TestBlockLayoutAllocations(t *testing.T) {
	for _, channels := range []int{1, 2, 4} {
		for _, outputs := range []int{0, 1, 2, 4} {
			render := layoutRenderer(t, channels, outputs, 129, true)
			if allocs := testing.AllocsPerRun(100, render); allocs != 0 {
				t.Fatalf("%d -> %d: %g warmed allocations",
					channels,
					outputs,
					allocs)
			}
		}
	}
}

func BenchmarkPCMLayouts(b *testing.B) {
	for _, channels := range []int{1, 2, 4} {
		for _, outputs := range []int{0, 1, 2, 4} {
			path := fmt.Sprintf("premix%d", outputs)
			if outputs == 0 {
				path = "direct"
			}
			for _, frames := range []int{128, 129, 960} {
				for _, blocks := range []bool{false, true} {
					name := fmt.Sprintf("in%d/%s/%d/blocks=%t",
						channels,
						path,
						frames,
						blocks)
					b.Run(name, func(b *testing.B) {
						render := layoutRenderer(b, channels, outputs, frames, blocks)
						render()
						b.ReportAllocs()
						b.ResetTimer()
						for range b.N {
							render()
						}
					})
				}
			}
		}
	}
}

func BenchmarkPolyphony(b *testing.B) {
	for _, voices := range []int{32, 128} {
		for _, blocks := range []bool{false, true} {
			b.Run(fmt.Sprintf("%d/blocks=%t", voices, blocks), func(b *testing.B) {
				raw := make([]byte, 4096)
				for idx := range raw {
					raw[idx] = byte(13*idx + idx/5)
				}

				inst := makeS3MInstrument()
				inst.Inst = &instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]{
					Sample:      pcm.NewSample(raw, len(raw), 1, pcm.SampleDataFormat8BitSigned),
					Loop:        &loop.Normal{Settings: loop.Settings{Begin: 120, End: 4090}},
					SustainLoop: &loop.Disabled{},
				}

				sources := make([]s3mTestVoice, voices)
				outputs := make([]render.Channel[period.Amiga], voices)
				positions := make([]sampling.Pos, voices)
				for idx := range sources {
					sources[idx] = makeS3MVoice()
					if err := sources[idx].Setup(&inst); err != nil {
						b.Fatal(err)
					}

					sources[idx].Attack()
					outputs[idx].GlobalVolume = 0.91
					outputs[idx].OutputFilter = filter.NewAmigaLPF(48000)
					positions[idx].Pos = idx * 23
				}

				bus := &mixing.StereoMixer{DisableBlockVoices: !blocks}
				bus.Begin(960, 1)
				b.ReportAllocs()
				b.ResetTimer()
				for range b.N {
					bus.Begin(960, 1)
					for idx, source := range sources {
						positions[idx] = bus.MixVoice(idx, panning.CenterAhead, source, &outputs[idx], positions[idx], 0.125+.013*float32(idx))
					}
				}
			})
		}
	}
}
