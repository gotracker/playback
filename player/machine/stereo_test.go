package machine

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/gotracker/opl2"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/output"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/player/sampler"
)

type stereoTestVoice struct {
	errorRenderVoice
	samples int
	ticks   int
}

func (v *stereoTestVoice) GetSample(sampling.Pos) volume.Matrix {
	v.samples++
	return volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{0.3, -0.2}}
}

func (v *stereoTestVoice) Tick() error {
	v.ticks++
	return nil
}

func premixFixture(silent int) *machine[stubPeriod, stubGV, stubGV, stubGV, stubPan] {
	engine := &machine[stubPeriod, stubGV, stubGV, stubGV, stubPan]{
		globals:        globals[stubGV]{bpm: 6, tempo: 6, gv: 0.75, mv: 0.5},
		ms:             &settings.MachineSettings[stubPeriod, stubGV, stubGV, stubGV, stubPan]{PeriodConverter: stubPeriodCalc{}},
		songData:       stubSongData{},
		actualOutputs:  make([]render.Channel[stubPeriod], 1),
		virtualOutputs: make([]render.Channel[stubPeriod], silent),
		pastNotes:      newPastNotes(silent),
	}

	engine.actualOutputs[0].StartVoice(&stereoTestVoice{}, nil)
	return engine
}

func TestMasterGainWithOPL(t *testing.T) {
	renderMix := func(pcm, chip, keyed bool, gain stubGV) []mixing.StereoFrame {
		engine := premixFixture(0)
		engine.gv = gain
		if !pcm {
			engine.actualOutputs = nil
		}

		out := sampler.NewSampler(8000, 2, 1, nil)
		out.Stereo = &mixing.StereoMixer{}
		if chip {
			if err := engine.setupOPL2(out); err != nil {
				t.Fatal(err)
			}
		}

		if keyed {
			engine.opl2.WriteReg(0x20, 0x21)
			engine.opl2.WriteReg(0x23, 0x21)
			engine.opl2.WriteReg(0x60, 0xf0)
			engine.opl2.WriteReg(0x63, 0xf0)
			engine.opl2.WriteReg(0xa0, 0x57)
			engine.opl2.WriteReg(0xb0, 0x31)
		}

		if err := engine.Render(out); err != nil {
			t.Fatal(err)
		}

		return out.Stereo.Frames
	}

	var fullPCM, fullFM []mixing.StereoFrame
	for _, gain := range []stubGV{1, 0.5, 0} {
		pcm := renderMix(true, false, false, gain)
		idle := renderMix(true, true, false, gain)
		fm := renderMix(false, true, true, gain)
		mixed := renderMix(true, true, true, gain)
		if gain == 1 {
			fullPCM, fullFM = pcm, fm
			if !slices.ContainsFunc(pcm, nonzeroFrame) || !slices.ContainsFunc(fm, nonzeroFrame) {
				t.Fatal("silent PCM or FM reference")
			}
		}

		for idx := range pcm {
			if pcm[idx] != idle[idx] {
				t.Fatalf("idle OPL changed frame %d at gain %v",
					idx,
					gain)
			}

			for side := range pcm[idx] {
				if pcm[idx][side] != fullPCM[idx][side]*gain.ToVolume() || fm[idx][side] != fullFM[idx][side]*gain.ToVolume() {
					t.Fatalf("incorrect bus gain %v at frame %d: PCM %v FM %v",
						gain,
						idx,
						pcm[idx],
						fm[idx])
				}

				if mixed[idx][side] != pcm[idx][side]+fm[idx][side] {
					t.Fatalf("mixed frame %d at gain %v: %v, PCM %v FM %v",
						idx,
						gain,
						mixed[idx],
						pcm[idx],
						fm[idx])
				}
			}
		}
	}
}

func nonzeroFrame(frame mixing.StereoFrame) bool { return frame != (mixing.StereoFrame{}) }

func BenchmarkPremixBuffers(b *testing.B) {
	for _, name := range []string{"Voice", "SilentSlots", "OPL2", "FlattenTo", "Flatten", "ReuseVoice", "ReuseSilentSlots", "ReuseOPL2", "ReusePCM"} {
		b.Run(name, func(b *testing.B) {
			silent := 0
			if strings.HasSuffix(name, "SilentSlots") {
				silent = 8
			}

			engine := premixFixture(silent)
			mix := mixing.Mixer{Channels: 2}
			buffers := [][]byte{make([]byte, 960*4)}
			var scratch mixing.MixBuffer
			formatter := sampling.GetFormatter(sampling.Format16BitLESigned)
			out := sampler.NewSampler(960, 2, 0.75, func(data *output.PremixData) {
				switch name {
				case "ReusePCM":
					scratch.Flatten(data.SamplesLen, data.Data)
					buffers[0] = scratch.AppendPCM(buffers[0][:0], 2, data.MixerVolume, formatter)
				case "FlattenTo":
					mix.FlattenTo(buffers, 2, data.SamplesLen, data.Data, data.MixerVolume, sampling.Format16BitLESigned)
				case "Flatten":
					buffers[0] = mix.Flatten(data.SamplesLen, data.Data, data.MixerVolume, sampling.Format16BitLESigned)
				}
			})
			out.ReusePremix = strings.HasPrefix(name, "Reuse")
			if strings.HasSuffix(name, "OPL2") {
				engine.hardwareSynths = []hardwareSynth{opl2Synth{}}
			}

			if err := engine.Render(out); err != nil {
				b.Fatal(err)
			}

			b.ReportAllocs()
			for b.Loop() {
				if err := engine.Render(out); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

type fadingTestVoice struct{ stereoTestVoice }

func (*fadingTestVoice) IsFadeout() bool     { return true }
func (v *fadingTestVoice) Underruns() uint64 { return uint64(v.samples) }

func TestRenderTelemetry(t *testing.T) {
	for _, direct := range []bool{false, true} {
		engine := premixFixture(3)
		engine.virtualOutputs[0].StartVoice(&stereoTestVoice{}, nil)
		engine.virtualOutputs[1].StartVoice(&fadingTestVoice{}, nil)
		engine.voiceSteals = 2
		var stats mixing.Telemetry
		out := sampler.NewSampler(129, 2, 1, nil)
		out.ReusePremix = true
		if direct {
			out.Stereo = &mixing.StereoMixer{Telemetry: &stats}
		} else {
			out.Mixer().Telemetry = &stats
		}

		renderTick := func() {
			if err := engine.Render(out); err != nil {
				t.Fatal(err)
			}
		}

		renderTick()
		if stats.Voices != (mixing.VoiceCounts{
			Physical:   3,
			Free:       1,
			Foreground: 1,
			PastNotes:  2,
			Fading:     1,
		}) || stats.VoiceSteals != 2 || stats.Fallbacks[mixing.FallbackVoice] != 3 || stats.Underruns != 129 || stats.OutputBlocks.Count() != 1 {
			t.Fatalf("direct=%v counts %+v steals %d fallback %v misses %d",
				direct,
				stats.Voices,
				stats.VoiceSteals,
				stats.Fallbacks,
				stats.Underruns)
		}

		initial := stats.BufferGrowth
		out.SampleRate = 2049
		renderTick()
		grown := stats.BufferGrowth
		out.SampleRate = 129
		if allocs := testing.AllocsPerRun(50, renderTick); allocs != 0 || initial == 0 || grown <= initial || stats.BufferGrowth != grown {
			t.Fatalf("direct=%v allocations %g growth %d -> %d -> %d",
				direct,
				allocs,
				initial,
				grown,
				stats.BufferGrowth)
		}
	}
}

func TestPremixReuse(t *testing.T) {
	for _, channels := range []int{1, 2, 4} {
		engine := premixFixture(2)
		engine.hardwareSynths = []hardwareSynth{opl2Synth{chip: opl2.NewChip(48000, false)}}
		engine.rowStringer = stubRowStringer{s: "first"}
		engine.ticker.current = Position{Order: 2, Row: 3}
		var current *output.PremixData
		out := sampler.NewSampler(129, channels, 0.6, func(data *output.PremixData) { current = data })
		renderTick := func() {
			if err := engine.Render(out); err != nil {
				t.Fatal(err)
			}
		}

		renderTick()
		owned := current
		mix := mixing.Mixer{Channels: channels}
		want := mix.Flatten(129, owned.Data, owned.MixerVolume, sampling.Format16BitLESigned)
		out.ReusePremix = true
		engine.ticker.current.Tick = 1
		renderTick()
		if len(current.Data) != 2 || len(current.Data[0]) != 3 || len(current.Data[1]) != 1 || current.Userdata.(*render.RowRender).RowText != nil {
			t.Fatalf("unexpected stem layout or metadata: %d channels",
				channels)
		}

		if got := mix.Flatten(129, current.Data, current.MixerVolume, sampling.Format16BitLESigned); !bytes.Equal(got, want) {
			t.Fatalf("owned and borrowed PCM differ: %d channels",
				channels)
		}

		current.Data[0][1].Data[0].Channels = 1
		if current.Data[0][2].Data[0].Channels != 0 {
			t.Fatal("silent stems alias")
		}

		engine.buffers.slots[3].Hardware[0] = 1234
		renderTick()
		if current.Data[0][1].Data[0].Channels != 0 || current.Data[1][0].Data[0].Get(0) != 0 {
			t.Fatal("stale silent data")
		}

		initial := cap(current.Data[0][0].Data)
		out.SampleRate = 2049
		renderTick()
		grown := cap(current.Data[0][0].Data)
		if grown <= initial || len(current.Data[1][0].Data) != 2049 {
			t.Fatal("expected voice and hardware buffers to grow")
		}

		out.SampleRate = 129
		if allocs := testing.AllocsPerRun(50, renderTick); allocs != 0 {
			t.Fatalf("%d channels: %g allocations per render",
				channels,
				allocs)
		}

		if cap(current.Data[0][0].Data) != grown || len(current.Data[0][0].Data) != 129 || owned.Userdata.(*render.RowRender).RowText == nil || owned == current {
			t.Fatal("storage or owned metadata did not survive resizing")
		}

		t.Logf("%d channels: voice capacity %d -> %d -> %d",
			channels,
			initial,
			grown,
			cap(current.Data[0][0].Data))
	}
}

func TestStereoVirtualVoiceAndHardware(t *testing.T) {
	m := machine[stubPeriod, stubGV, stubGV, stubGV, stubPan]{
		globals: globals[stubGV]{
			bpm:   6,
			tempo: 6,
			gv:    0.75,
			mv:    0.5,
		},
		ms: &settings.MachineSettings[stubPeriod, stubGV, stubGV, stubGV, stubPan]{
			PeriodConverter: stubPeriodCalc{},
		},
		songData:       stubSongData{},
		actualOutputs:  make([]render.Channel[stubPeriod], 1),
		virtualOutputs: make([]render.Channel[stubPeriod], 2),
		hardwareSynths: []hardwareSynth{&stubHardwareSynth{}},
	}

	var actual, virtual stereoTestVoice
	m.actualOutputs[0].StartVoice(&actual, nil)
	m.virtualOutputs[1].StartVoice(&virtual, nil)
	var want []byte
	s := sampler.NewSampler(8, 2, 0.75, func(d *output.PremixData) {
		want = (mixing.Mixer{Channels: 2}).Flatten(d.SamplesLen, d.Data, d.MixerVolume, sampling.Format16BitLESigned)
	})
	if err := m.Render(s); err != nil {
		t.Fatal(err)
	}

	var slots []int
	s.Stereo = &mixing.StereoMixer{
		Route: func(slot int, a mixing.StereoMatrix) mixing.StereoMatrix {
			slots = append(slots, slot)
			return a
		},
	}

	if m.Render(s) == nil {
		t.Fatal("expected error with two output modes")
	}

	s.OnGenerate = nil
	engineRow := stubRowStringer{s: "row"}
	m.rowStringer = engineRow
	m.ticker.current = Position{Order: 4, Row: 3}
	callbacks := 0
	s.OnStereo = func(row render.RowRender, bus *mixing.StereoMixer) {
		callbacks++
		if row.Order != 4 || row.Row != 3 || row.RowText != engineRow || !bytes.Equal(bus.AppendPCM16LE(nil), want) {
			t.Fatal("direct callback missing metadata or post-master audio")
		}
	}
	if err := m.Render(s); err != nil {
		t.Fatal(err)
	}
	if callbacks != 1 {
		t.Fatalf("expected one stereo callback, got %d", callbacks)
	}

	if len(slots) != 2 || slots[0] != 0 || slots[1] != 2 {
		t.Fatalf("wrong slots: %v", slots)
	}

	if actual.ticks != 2 || virtual.ticks != 2 || actual.samples != 16 || virtual.samples != 16 {
		t.Fatal("incorrect software voice lifetime")
	}

	if got := s.Stereo.AppendPCM16LE(nil); !bytes.Equal(got, want) {
		t.Fatalf("hardware-adjusted PCM mismatch: got %v want %v", got, want)
	}

	s.Mixer().Channels = 4
	if m.Render(s) == nil {
		t.Fatal("expected error for non-stereo bus")
	}
}
