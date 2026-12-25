package machine

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/gotracker/opl2"
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/output"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/voice/mixer"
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

func TestMacroDryRatio(t *testing.T) {
	engine := premixFixture(0)
	engine.channels = make([]channel[stubPeriod, stubGV, stubGV, stubGV, stubPan], 1)
	current := &engine.channels[0]
	current.prev.InstrumentNumber = 1
	current.target.Inst = &instrument.Instrument[stubPeriod, stubGV, stubGV, stubPan]{}
	current.target.Inst.Static.PluginSlot = 3
	engine.echoes.slots = []*echoSlot{nil, {}, {}, {}}
	engine.echoes.channels = []uint32{2}
	engine.us.InstrumentRoutes = map[int]uint32{1: 1}
	var table filter.MacroTable
	copy(table.Parameterized[0][:], "F0F003z")
	copy(table.Fixed[0][:], "F0F00380")
	apply := func(value byte, slot int, want float32) {
		t.Helper()
		if err := table.Apply(engine, 0, 0, value, false); err != nil {
			t.Fatal(err)
		}

		effect := engine.echoes.slots[slot]
		if effect.mix.DryRatio != want || effect.settings.WetDryMix != 0 {
			t.Fatal(slot, value, effect.mix, effect.settings)
		}
	}

	apply(0, 1, 1)
	apply(128, 1, 1)
	engine.us.InstrumentRoutes = nil
	apply(63, 2, 64.0/127)
	engine.echoes.channels = nil
	apply(0, 3, 1)
	apply(127, 3, 0)
	current.target.Inst = nil
	apply(0, 3, 0)
}

func TestEchoMixModes(t *testing.T) {
	input := mixing.StereoFrame{0.75, -0.5}
	effect := mixing.StereoFrame{0.25, 0.5}
	for _, test := range []struct {
		mode, flags uint8
		want        mixing.StereoFrame
	}{
		{0, 0, mixing.StereoFrame{0.75, 0.5}},
		{1, 0, mixing.StereoFrame{0.375, -1.25}},
		{2, 0, mixing.StereoFrame{-0.125, 0.75}},
		{3, 0, mixing.StereoFrame{0.875, -1.25}},
		{4, 0, mixing.StereoFrame{0.875, 0}},
		{5, 0, mixing.StereoFrame{-1.25, -1.75}},
		{6, 0, mixing.StereoFrame{1.875, -0.25}},
		{0, 4, mixing.StereoFrame{1.5, 0}},
		{6, 4, mixing.StereoFrame{1.875, -0.25}},
		{0, 8, mixing.StereoFrame{-0.5, 1}},
		{5, 8, mixing.StereoFrame{0.25, -0.25}},
	} {
		slot := filter.SlotMix{Flags: test.flags, Mode: test.mode, DryRatio: 0.25, Gain: 20}
		if got := prepareSlotMix(slot).frame(input, effect); got != test.want {
			t.Errorf("mode %d flags %d: %v, want %v",
				test.mode,
				test.flags,
				got,
				test.want)
		}
	}
}

func TestReverbAndQuirkOverrides(t *testing.T) {
	engine := premixFixture(0)
	engine.channels = make([]channel[stubPeriod, stubGV, stubGV, stubGV, stubPan], 1)
	engine.us.SongReverbOverride.Set(false)
	engine.us.Quirks.Profile.Set("ft2.10")
	engine.us.Quirks.FT2ExtendedZeroSpeedOverride.Set(false)
	if err := engine.SetChannelReverb(0, true); err != nil || engine.channels[0].reverb || len(engine.echoes.slots) != 0 {
		t.Fatal("song enabled reverb despite explicit disable", err)
	}

	if resolveQuirks(engine.ms.Quirks, engine.us).FT2ExtendedZeroSpeed {
		t.Fatal("individual quirk did not take priority over tracker profile")
	}

	engine.us.Reset()
	engine.us.Quirks.Profile.Set("ft2.10")
	if err := engine.SetChannelReverb(0, true); err != nil || !engine.channels[0].reverb || !resolveQuirks(engine.ms.Quirks, engine.us).FT2ExtendedZeroSpeed {
		t.Fatal("override survived song reset", err)
	}
}

func TestReverbRackDrain(t *testing.T) {
	var rack echoSlots
	rack.enablePlate(8)
	path := rack.slots[0].path(mixing.SourceRoute{})
	path.begin(64, 8000, 1, nil)
	path.bus.Frames[0][0] = 0.5
	rack.mix(nil, 64, 8000, nil)
	rack.mix(nil, 32, 8000, nil)
	if got := rack.pending(); got != 40000-32 {
		t.Fatalf("drain renewed the send: %d frames left",
			got)
	}

	path.begin(64, 8000, 1, nil)
	rack.mix(nil, 64, 8000, nil)
	if got := rack.pending(); got != 40000 {
		t.Fatalf("silent send left %d frames",
			got)
	}

	rack.mix(nil, 40000, 8000, nil)
	if rack.pending() != 0 || len(rack.mix(nil, 64, 8000, nil)) != 0 {
		t.Fatal("rack continued rendering after the tail ended")
	}
}

func TestEchoMiddleSubtract(t *testing.T) {
	var source, destination echoPath
	source.begin(1, 8000, 1, nil)
	destination.begin(1, 8000, 1, nil)
	source.bus.Frames[0] = mixing.StereoFrame{0.25, 0.5}
	destination.bus.Frames[0] = mixing.StereoFrame{0.75, -0.125}
	source.mix(nil, 1, 8000, filter.SlotMix{Mode: 4}, &destination)
	if got := destination.bus.Frames[0]; got != (mixing.StereoFrame{-0.125, -0.5}) {
		t.Fatalf("middle subtraction into existing slot: %v",
			got)
	}

	var rack echoSlots
	rack.slots = []*echoSlot{nil, {mix: filter.SlotMix{Mode: 4}, paths: []*echoPath{&source}}}
	source.begin(1, 8000, 1, nil)
	source.bus.Frames[0] = mixing.StereoFrame{0.25, 0.5}
	flushed := 0
	prior := mixing.ChannelData{{Volume: 1, SamplesLen: 1, PanMatrix: volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, 1}}, Data: mixing.MixBuffer{{Channels: 2, StaticMatrix: volume.StaticMatrix{0.75, -0.125}}}, Flush: func() { flushed++ }}}
	var mixed mixing.MixBuffer
	mixed.Flatten(1, []mixing.ChannelData{rack.mix(nil, 1, 8000, prior)})
	if mixed[0].StaticMatrix != (volume.StaticMatrix{-0.125, -0.5}) || flushed != 1 {
		t.Fatalf("middle subtraction into premix %v, flush count %d",
			mixed,
			flushed)
	}
}

func TestDualOPL2Output(t *testing.T) {
	newChip := func(pitch uint8) *opl2.Chip {
		chip := opl2.NewChip(48000, false)
		chip.WriteReg(0x20, 0x21)
		chip.WriteReg(0x23, 0x21)
		chip.WriteReg(0x60, 0xf0)
		chip.WriteReg(0x63, 0xf0)
		chip.WriteReg(0xa0, pitch)
		chip.WriteReg(0xb0, 0x31)
		return chip
	}

	dual := opl2Synth{chip: newChip(0x57), right: newChip(0xd1)}
	left, right := newChip(0x57), newChip(0xd1)
	var buffer mixer.Buffer
	for _, frames := range []int{257, 431} {
		got, _, err := dual.RenderTick(nil, mixer.Details{Samples: frames, Buffer: &buffer})
		if err != nil {
			t.Fatal(err)
		}

		first, second := make([]int32, frames), make([]int32, frames)
		left.GenerateBlock2(uint(frames), first)
		right.GenerateBlock2(uint(frames), second)
		if slices.Equal(first, second) {
			t.Fatal("test pitches did not produce distinct signals")
		}

		for frame := range frames {
			want := volume.StaticMatrix{volume.Volume(first[frame]) / 32768, volume.Volume(second[frame]) / 32768}
			if got.Data[frame].Channels != 2 || got.Data[frame].StaticMatrix != want {
				t.Fatalf("frame %d: got %v, want %v",
					frame,
					got.Data[frame],
					want)
			}
		}
	}
}

func TestOpalPreamp(t *testing.T) {
	stream := newOpalOutput(44100)
	buffer := make(mixing.MixBuffer, 1)
	for _, test := range []struct {
		level, factor int
	}{
		{26, 3341},
		{36, 4626},
		{48, 6169},
		{64, 8225},
	} {
		stream.setPreamp(test.level)
		for sample := range 32768 {
			stream.phase = 0
			stream.previous = [2]int16{int16(sample), -int16(sample)}
			stream.render(buffer)
			for side, input := range stream.previous {
				want := max(-32768, min(32767, (int(input)*test.factor+2048)>>12))
				if got := buffer[0].Get(side).ToIntSample(16); int(got) != want {
					t.Fatalf("preamp %d sample %d: got %d, want %d",
						test.level,
						input,
						got,
						want)
				}
			}
		}
	}
}

func TestOpalResampling(t *testing.T) {
	for _, rate := range []int{8000, 44100, 48000} {
		stream := newOpalOutput(rate)
		reference := opl2.NewOpal(49716)
		for _, chip := range []*opl2.Opal{stream.chip, reference} {
			for _, bank := range []uint32{0, 256} {
				chip.WriteReg(bank+0x20, 0x21)
				chip.WriteReg(bank+0x23, 0x21)
				chip.WriteReg(bank+0x60, 0xf0)
				chip.WriteReg(bank+0x63, 0xd4)
				chip.WriteReg(bank+0x83, 0x49)
				chip.WriteReg(bank+0xc0, 0x10+uint8(bank>>4))
				chip.WriteReg(bank+0xa0, uint8(0x80+bank/4))
				chip.WriteReg(bank+0xb0, 0x3e)
			}
		}

		const total = 4117
		frames := make(mixing.MixBuffer, total)
		start := 0
		for _, end := range []int{1, 38, 509, 1102, 2048, 2049, 3890, total} {
			if start == 2048 {
				stream.chip.WriteReg(0xb0, 0x1e)
			}

			stream.render(frames[start:end])
			start = end
		}

		raw := make([][2]int16, 2+total*49716/rate)
		for sample := 2; sample < len(raw); sample++ {
			if sample == 2+2047*49716/rate {
				reference.WriteReg(0xb0, 0x1e)
			}

			raw[sample][0], raw[sample][1] = reference.Output()
		}

		var energy [2]float64
		for frame, pair := range frames {
			pos, remainder := frame*49716/rate, frame*49716%rate
			fraction := int64(float64(remainder)*65536/float64(rate) + 0.5)
			for side, prev := range raw[pos] {
				want := int64(prev) + (int64(raw[pos+1][side])-int64(prev))*fraction/65536
				if pair.StaticMatrix[side] != mixing.VolumeFromMixUnits(want*6169) {
					t.Fatalf("%d Hz frame %d side %d: got %g want %d",
						rate,
						frame,
						side,
						pair.StaticMatrix[side],
						want)
				}

				energy[side] += float64(want * want)
			}
		}

		if energy[0] == 0 || energy[1] == 0 {
			t.Fatalf("silent register stream at %d Hz: %v",
				rate,
				energy)
		}
	}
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
