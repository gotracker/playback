package mixing_test

import (
	"slices"
	"testing"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/render"
)

type monoTestVoice struct {
	insert filter.Filter
	blocks int
}

func signal(pos sampling.Pos) volume.Volume {
	return volume.Volume(float32(pos.Pos%13)-6+pos.Frac) * 0.125
}

func (v *monoTestVoice) GetSample(pos sampling.Pos) volume.Matrix {
	dry := volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{signal(pos)}}
	return v.insert.Filter(dry.Apply(0.34))
}

func (v *monoTestVoice) PrepareMonoVoice() (mixing.MonoSource, mixing.MonoStage, bool) {
	stage, ok := mixing.NewMonoStage(nil, 0.34, v.insert)
	return v, stage, ok
}

func (*monoTestVoice) SupportsMono() bool { return true }

func (v *monoTestVoice) RenderMono(dst []volume.Volume, pos sampling.Pos, step float32) sampling.Pos {
	v.blocks++
	for idx := range dst {
		dst[idx] = signal(pos)
		pos.Add(step)
	}

	return pos
}

type scalarInterface interface{ filter.Filter }
type onlyScalar struct{ scalarInterface }

type stereoTestSource struct {
	insert   filter.Filter
	channels int
	blocks   int
}

func (v *stereoTestSource) GetSample(pos sampling.Pos) volume.Matrix {
	value := signal(pos)
	dry := volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{value, .25 - value}}
	return v.insert.Filter(dry.Apply(.34))
}

func (v *stereoTestSource) PrepareBlockVoice() (mixing.BlockSource, mixing.BlockStage, bool) {
	stage, ok := mixing.NewBlockStage(nil, .34, v.insert)
	return v, stage, ok
}

func (v *stereoTestSource) BlockChannels() int { return v.channels }

func (v *stereoTestSource) RenderStereo(left, right []volume.Volume, pos sampling.Pos, step float32) sampling.Pos {
	v.blocks++
	for idx := range left {
		left[idx] = signal(pos)
		right[idx] = .25 - left[idx]
		pos.Add(step)
	}
	return pos
}

func TestPremixDeclinesBeforeRendering(t *testing.T) {
	stats := &mixing.Telemetry{}
	mix := mixing.Mixer{Channels: 2, Telemetry: stats}
	pan := mixing.PanMixerStereo.GetMixingMatrix(panning.CenterAhead, .5)
	voice := &stereoTestSource{insert: filter.NewAmigaLPF(48000)}
	ref := &stereoTestSource{insert: voice.insert.Clone(), channels: 2}
	out := &render.Channel[period.Amiga]{GlobalVolume: .53, PluginFilter: filter.NewAmigaLPF(48000)}
	refOut := &render.Channel[period.Amiga]{GlobalVolume: .53, PluginFilter: out.PluginFilter.Clone()}
	pos := sampling.Pos{Pos: 3, Frac: .125}
	dst := mix.NewMixBuffer(129)
	dst[0] = volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, -1}}
	want := slices.Clone(dst)
	decline := func() {
		t.Helper()
		next, ok := mix.MixBlocks(dst, pan, voice, out, pos, .25)
		if ok || next != pos || voice.blocks != 0 || !slices.Equal(dst, want) {
			t.Fatal("declined block advanced the voice or changed the output")
		}
	}
	for _, voice.channels = range []int{0, 3, 4} {
		decline()
	}
	voice.channels = 2
	mix.DisableBlockVoices = true
	decline()
	mix.DisableBlockVoices = false
	mix.Channels = 3
	decline()
	mix.Channels = 2
	out.PluginFilter = onlyScalar{out.PluginFilter}
	decline()
	out.PluginFilter = out.PluginFilter.(onlyScalar).scalarInterface
	voice.insert = onlyScalar{voice.insert}
	decline()
	voice.insert = voice.insert.(onlyScalar).scalarInterface
	mix.MixBlocks(dst, pan, struct{ sampling.SampleStream }{voice}, out, pos, .25)
	mix.MixBlocks(dst, pan, voice, struct{ mixing.SampleFilter }{out}, pos, .25)
	next, ok := mix.MixBlocks(dst, pan, voice, out, pos, .25)
	for idx := range want {
		want[idx].Accumulate(pan.ApplyToMatrix(refOut.ApplyFilter(ref.GetSample(pos)).Apply(1)))
		pos.Add(.25)
	}

	if !ok || next != pos || voice.blocks != 2 || !slices.Equal(dst, want) {
		t.Fatal("filter history or accumulation changed after a declined block")
	}

	wantFallbacks := mixing.FallbackCounts{
		mixing.FallbackDisabled: 1, mixing.FallbackOutput: 1, mixing.FallbackSource: 3,
		mixing.FallbackChannel: 1, mixing.FallbackVoice: 1, mixing.FallbackChannelStage: 1, mixing.FallbackVoiceStage: 1,
	}

	if stats.VoiceBlocks.Count() != 2 || stats.BufferGrowth != 2 || stats.Fallbacks != wantFallbacks {
		t.Fatalf("unexpected premix counters: %v, %d blocks, %d growths",
			stats.Fallbacks,
			stats.VoiceBlocks.Count(),
			stats.BufferGrowth)
	}
}

func TestStereoBlockOrderAndFallback(t *testing.T) {
	insert := filter.NewITResonantFilter(0xc0, 0xa0, true, true)
	insert.SetPlaybackRate(48000)
	voice := &stereoTestSource{insert: insert, channels: 2}
	ref := &stereoTestSource{insert: insert.Clone(), channels: 2}
	out := &render.Channel[period.Amiga]{PluginFilter: filter.NewAmigaLPF(48000), GlobalVolume: 0.53, OutputFilter: filter.NewAmigaLPF(48000)}
	refOut := &render.Channel[period.Amiga]{PluginFilter: out.PluginFilter.Clone(), GlobalVolume: out.GlobalVolume, OutputFilter: out.OutputFilter.Clone()}
	bus := mixing.StereoMixer{Telemetry: &mixing.Telemetry{}}
	scalar := mixing.StereoMixer{DisableBlockVoices: true}
	pos := sampling.Pos{Frac: 0.25}
	for tick, size := range []int{1, 127, 128, 129, 513} {
		bus.Begin(size, 0.63)
		scalar.Begin(size, 0.63)
		switch tick {
		case 1:
			bus.Route = func(int, mixing.StereoMatrix) mixing.StereoMatrix { return mixing.StereoMatrix{} }
		case 2:
			bus.Route = func(int, mixing.StereoMatrix) mixing.StereoMatrix {
				return mixing.StereoMatrix{{0.75, -0.1}, {0.4, 0.9}}
			}
		}

		scalar.Route = bus.Route
		voice.blocks = 0
		expected := (size + 127) / 128
		if tick == 3 {
			out.OutputFilter = onlyScalar{out.OutputFilter}
			expected = 0
		}

		pan := panning.Position{Angle: 0.72, Distance: 1.1}
		got := bus.MixVoice(0, pan, voice, out, pos, 0.227)
		pos = scalar.MixVoice(0, pan, ref, refOut, pos, 0.227)
		if tick == 3 {
			out.OutputFilter = out.OutputFilter.(onlyScalar).scalarInterface
		}

		if got != pos || !slices.Equal(bus.Frames, scalar.Frames) || voice.blocks != expected || ref.blocks != 0 {
			t.Fatalf("stereo mismatch at tick %d: %d blocks, expected %d, cursor %v vs %v",
				tick,
				voice.blocks,
				expected,
				got,
				pos)
		}
	}

	if bus.Telemetry.Fallbacks[mixing.FallbackChannelStage] != 1 || bus.Telemetry.VoiceBlocks.Count() != 8 {
		t.Fatal("wrong filter fallback or partial block count")
	}
}

func TestBlockOrderAndFallback(t *testing.T) {
	ref := &monoTestVoice{insert: filter.NewAmigaLPF(48000)}
	voice := &monoTestVoice{insert: ref.insert.Clone()}
	refOut := &render.Channel[period.Amiga]{PluginFilter: filter.NewAmigaLPF(48000),
		GlobalVolume: 0.53, OutputFilter: filter.NewAmigaLPF(48000)}
	out := &render.Channel[period.Amiga]{PluginFilter: refOut.PluginFilter.Clone(),
		GlobalVolume: refOut.GlobalVolume, OutputFilter: refOut.OutputFilter.Clone()}
	scalar := mixing.StereoMixer{DisableBlockVoices: true}
	var block mixing.StereoMixer
	pos := sampling.Pos{Pos: 3, Frac: 0.2}
	for tick, size := range []int{0, 1, 127, 128, 129, 513, 33} {
		fallback := tick == 3
		if fallback {
			out.OutputFilter = onlyScalar{out.OutputFilter}
		}

		matrix := mixing.StereoMatrix{{0.7, -0.4}, {0.25, 0.9}}
		if tick == 2 {
			matrix = mixing.StereoMatrix{}
		}

		route := func(_ int, _ mixing.StereoMatrix) mixing.StereoMatrix { return matrix }
		scalar.Route, block.Route = route, route
		scalar.Begin(size, 0.75)
		block.Begin(size, 0.75)
		voice.blocks = 0
		got := block.MixVoice(0, panning.CenterAhead, voice, out, pos, 0.227)
		pos = scalar.MixVoice(0, panning.CenterAhead, ref, refOut, pos, 0.227)
		if fallback {
			out.OutputFilter = out.OutputFilter.(onlyScalar).scalarInterface
		}

		if got != pos || !slices.Equal(scalar.Frames, block.Frames) {
			t.Fatalf("frame or position mismatch on tick %d",
				tick)
		}

		expected := (size + 127) / 128
		if fallback {
			expected = 0
		}

		if voice.blocks != expected || ref.blocks != 0 {
			t.Fatalf("expected %d blocks, got %d (scalar %d)",
				expected,
				voice.blocks,
				ref.blocks)
		}
	}
}

func TestPremixBlockDefaultAndOptOut(t *testing.T) {
	voice := &monoTestVoice{insert: filter.NewAmigaLPF(48000)}
	ref := &monoTestVoice{insert: voice.insert.Clone()}
	out := &render.Channel[period.Amiga]{GlobalVolume: 0.53}
	mix := mixing.Mixer{Channels: 2}
	dst := mix.NewMixBuffer(129)
	pan := mixing.PanMixerStereo.GetMixingMatrix(panning.CenterAhead, 0.75)
	pos := sampling.Pos{Pos: 2, Frac: 0.125}
	next, ok := mix.MixMono(dst, pan, voice, out, pos, 0.227)
	if !ok || voice.blocks != 2 {
		t.Fatalf("expected two blocks, got %d",
			voice.blocks)
	}

	for idx, frame := range dst {
		want := pan.ApplyToMatrix(out.ApplyFilter(ref.GetSample(pos)).Apply(1))
		if frame != want {
			t.Fatalf("frame %d: got %v, want %v",
				idx,
				frame,
				want)
		}
		pos.Add(0.227)
	}
	if next != pos {
		t.Fatalf("cursor %v, want %v",
			next,
			pos)
	}
	mix.DisableBlockVoices = true
	if next, ok := mix.MixMono(dst, pan, voice, out, pos, 0.227); ok || next != pos || voice.blocks != 2 {
		t.Fatal("disabled premix advanced the block source")
	}
}

func TestMonoSteadyStateAllocs(t *testing.T) {
	bus := &mixing.StereoMixer{Telemetry: &mixing.Telemetry{}}
	voice := &monoTestVoice{insert: filter.NewAmigaLPF(48000)}
	out := &render.Channel[period.Amiga]{GlobalVolume: 1, OutputFilter: filter.NewAmigaLPF(48000)}
	run := func() {
		bus.Begin(960, 1)
		bus.MixVoice(0, panning.CenterAhead, voice, out, sampling.Pos{}, .185)
	}

	if allocs := testing.AllocsPerRun(100, run); allocs != 0 {
		t.Fatalf("got %v heap allocations per warmed mixer call",
			allocs)
	}
}
