package load

import (
	"math"
	"slices"
	"testing"

	xmfile "github.com/gotracker/goaudiofile/music/tracked/xm"

	"github.com/gotracker/playback/format/common"
	xmPan "github.com/gotracker/playback/format/xm/panning"
	xmPeriod "github.com/gotracker/playback/format/xm/period"
	xmSettings "github.com/gotracker/playback/format/xm/settings"
	xmVoice "github.com/gotracker/playback/format/xm/voice"
	xmVolume "github.com/gotracker/playback/format/xm/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/pcm"
)

func init() {
	machine.RegisterMachine(xmSettings.GetMachineSettings[period.Amiga]())
	machine.RegisterMachine(xmSettings.GetMachineSettings[period.Linear]())
}

func xmPitchPlayer(t *testing.T, flags xmfile.HeaderFlags, samples []xmfile.SampleHeader, rows []xmfile.PatternRow) machine.MachineTicker {
	t.Helper()
	inst := xmfile.InstrumentHeader{Samples: samples}
	if len(samples) > 1 {
		inst.SampleNumber[50] = 1
	}

	return xmTestPlayer(t, flags, []xmfile.InstrumentHeader{inst}, rows)
}

func xmTestPlayer(t *testing.T, flags xmfile.HeaderFlags, instruments []xmfile.InstrumentHeader, rows []xmfile.PatternRow) machine.MachineTicker {
	t.Helper()
	var file xmfile.File
	file.Head.Flags, file.Head.SongLength = flags, 1
	file.Head.DefaultSpeed, file.Head.DefaultTempo = 3, 125
	file.Instruments = instruments
	file.Patterns = []xmfile.Pattern{{Data: rows}}
	data, err := convertXmFileToSong(&file, nil)
	if err != nil {
		t.Fatal(err)
	}

	var user settings.UserSettings
	user.Reset()
	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	return player
}

func TestXMEmptyInstrument(t *testing.T) {
	raw := make([]byte, 8192)
	for pos := range raw {
		raw[pos] = 64
	}

	sample := xmfile.SampleHeader{Length: uint32(len(raw)), Volume: 64, Panning: 128, SampleData: raw}
	for _, flags := range []xmfile.HeaderFlags{0, xmfile.HeaderFlagLinearSlides} {
		player := xmTestPlayer(t, flags, []xmfile.InstrumentHeader{{Samples: []xmfile.SampleHeader{sample}}, {}}, []xmfile.PatternRow{
			{{Flags: 3, Note: 49, Instrument: 1}},
			{{Flags: 0x1b, Note: 49, Instrument: 2, Effect: 12, EffectParameter: 64}},
			{{Flags: 1, Note: 61}},
			{{Flags: 0x18, Effect: 0x1b, EffectParameter: 1}},
			{{Flags: 3, Note: 49, Instrument: 1}},
			{{Flags: xmfile.ChannelFlagsAll, Note: 61, Instrument: 0}},
		})
		out := sampler.NewSampler(25600, 2, 0.5, nil)
		out.Stereo = &mixing.StereoMixer{}
		for tick := range 18 {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			frames := out.Stereo.Frames
			if tick == 3 {
				for index, frame := range frames[:24] {
					want := volume.Volume(23-index) / 256
					if frame != (mixing.StereoFrame{want, want}) {
						t.Fatalf("flags %d cut frame %d: got %v, want %g per side",
							flags,
							index,
							frame,
							want)
					}
				}

				frames = frames[24:]
			}

			audible := slices.ContainsFunc(frames, func(frame mixing.StereoFrame) bool { return frame[0] != 0 || frame[1] != 0 })
			if want := tick < 3 || tick >= 12; audible != want {
				t.Fatalf("flags %d tick %d: audible %t, want %t",
					flags,
					tick,
					audible,
					want)
			}
		}
	}
}

func TestXMRememberedInstrumentPan(t *testing.T) {
	sample := xmfile.SampleHeader{
		Length: 4, Volume: 48, Panning: 64, SampleData: []byte{64, 64, 64, 64},
		Flags: xmfile.SampleFlags(xmfile.SampleLoopModeEnabled), LoopLength: 4,
	}

	for _, flags := range []xmfile.HeaderFlags{0, xmfile.HeaderFlagLinearSlides} {
		player := xmPitchPlayer(t, flags, []xmfile.SampleHeader{sample}, []xmfile.PatternRow{
			{{Flags: 2, Instrument: 1}},
			{{Flags: 0x19, Note: 49, Effect: 14, EffectParameter: 0xd1}},
		})
		out := sampler.NewSampler(44100, 2, 1, nil)
		out.Stereo = &mixing.StereoMixer{}
		for tick := range 5 {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			frame := out.Stereo.Frames[256]
			if tick < 4 && frame != (mixing.StereoFrame{}) || tick == 4 && (frame[0] <= frame[1] || frame[1] <= 0) {
				t.Fatalf("flags %d tick %d: unexpected delayed note or sample pan %v",
					flags,
					tick,
					frame)
			}
		}
	}
}

func TestXMColumnPanWithOffset(t *testing.T) {
	data := make([]byte, 1024)
	for index := 512; index < len(data); index++ {
		data[index] = 64
	}

	sample := xmfile.SampleHeader{Length: uint32(len(data)), Volume: 64, Panning: 146, SampleData: data}
	player := xmPitchPlayer(t, xmfile.HeaderFlagLinearSlides, []xmfile.SampleHeader{sample}, []xmfile.PatternRow{
		{{Flags: 0x1f, Note: 49, Instrument: 1, Volume: 0xc2, Effect: 9, EffectParameter: 2}},
	})
	out := sampler.NewSampler(44100, 2, 1, nil)
	out.Stereo = &mixing.StereoMixer{}
	if err := player.Tick(out); err != nil {
		t.Fatal(err)
	}

	if got := out.Stereo.Frames[31]; got != (mixing.StereoFrame{21.0 / 128, 3.0 / 128}) {
		t.Fatalf("offset 512 with pan 32: got %v",
			got)
	}
}

func TestXMRetriggerEnvelopeRamp(t *testing.T) {
	inst := xmfile.InstrumentHeader{VolFlags: xmfile.EnvelopeFlagEnabled, VolPoints: 2}
	inst.VolEnv[0] = xmfile.EnvPoint{Y: 64}
	inst.VolEnv[1] = xmfile.EnvPoint{X: 4, Y: 63}
	inst.Samples = []xmfile.SampleHeader{{
		Length: 4, Volume: 64, Panning: 128, SampleData: []byte{64, 64, 64, 64},
		Flags: xmfile.SampleFlags(xmfile.SampleLoopModeEnabled), LoopLength: 4,
	}}
	player := xmTestPlayer(t, xmfile.HeaderFlagLinearSlides, []xmfile.InstrumentHeader{inst}, []xmfile.PatternRow{
		{{Flags: 0x1b, Note: 49, Instrument: 1, Effect: 0x1b, EffectParameter: 1}},
	})
	out := sampler.NewSampler(25600, 2, 1, nil)
	out.Stereo = &mixing.StereoMixer{}
	for tick, first := range []int{86, 736 + 85, 733 + 85} {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		for frame, gain := range map[int]int{0: first, 23: 768 - 3*tick, 511: 768 - 3*tick} {
			want := volume.Volume(gain) / 8192
			if got := out.Stereo.Frames[frame]; got != (mixing.StereoFrame{want, want}) {
				t.Fatalf("tick %d frame %d: got %v, want %g per side",
					tick,
					frame,
					got,
					want)
			}
		}
	}
}

func TestXMRenderedPitch(t *testing.T) {
	const outputRate = 48000
	const transition = 500
	for _, test := range []struct {
		flags    xmfile.HeaderFlags
		key      uint8
		relative int8
		fine     int8
		hz       float64
	}{
		{0, 49, 0, 0, 8363},
		{0, 49, 0, 7, 8363},
		{0, 49, 0, 64, 8604.1875},
		{0, 61, -12, 64, 8604.1875},
		{xmfile.HeaderFlagLinearSlides, 49, 0, 7, 8363},
		{xmfile.HeaderFlagLinearSlides, 49, 0, 64, 8608},
		{xmfile.HeaderFlagLinearSlides, 37, 12, 0, 8363},
	} {
		raw := make([]byte, 4096)
		for pos := transition; pos < len(raw); pos++ {
			raw[pos] = 96
		}

		sample := xmfile.SampleHeader{Length: uint32(len(raw)), Volume: 64, Panning: 128, Finetune: test.fine, RelativeNoteNumber: test.relative, SampleData: raw}
		player := xmPitchPlayer(t, test.flags, []xmfile.SampleHeader{sample}, []xmfile.PatternRow{{{Flags: 3, Note: test.key, Instrument: 1}}})
		out := sampler.NewSampler(outputRate, 2, 0.5, nil)
		out.Stereo = &mixing.StereoMixer{}
		var frames []mixing.StereoFrame
		for range 3 {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			frames = append(frames, out.Stereo.Frames...)
		}

		first := slices.IndexFunc(frames, func(frame mixing.StereoFrame) bool { return frame[0] > frames[len(frames)-1][0]/2 })
		if want := int(math.Ceil((transition - 0.5) * outputRate / test.hz)); first != want {
			t.Errorf("%+v: transition at frame %d, want %d",
				test,
				first,
				want)
		}
	}
}

func TestXMKeyOff(t *testing.T) {
	for _, test := range []struct {
		name     string
		envelope bool
		row      xmfile.PatternRow
		levels   [6]int
	}{
		{"immediate", false, xmfile.PatternRow{{Flags: 0x08, Effect: 0x14}}, [6]int{}},
		{"delayed", false, xmfile.PatternRow{{Flags: 0x18, Effect: 0x14, EffectParameter: 2}}, [6]int{8, 8}},
		{"past-row", false, xmfile.PatternRow{{Flags: 0x18, Effect: 0x14, EffectParameter: 3}}, [6]int{8, 8, 8, 8, 8, 8}},
		{"release", true, xmfile.PatternRow{{Flags: 0x18, Effect: 0x14}}, [6]int{8, 7, 6, 5, 4, 3}},
		{"delayed-release", true, xmfile.PatternRow{{Flags: 0x18, Effect: 0x14, EffectParameter: 2}}, [6]int{8, 8, 8, 7, 6, 5}},
		{"ignore-note", false, xmfile.PatternRow{{Flags: 0x19, Note: 61, Effect: 0x14}}, [6]int{}},
		{"ignore-instrument", false, xmfile.PatternRow{{Flags: 0x1b, Note: 61, Instrument: 2, Effect: 0x14}}, [6]int{8, 7, 6, 5, 4, 3}},
		{"ignore-instrument-envelope", true, xmfile.PatternRow{{Flags: 0x1b, Note: 61, Instrument: 2, Effect: 0x14}}, [6]int{8, 7, 6, 5, 4, 3}},
		{"with-volume", false, xmfile.PatternRow{{Flags: 0x1c, Volume: 0x50, Effect: 0x14}}, [6]int{8, 7, 6, 5, 4, 3}},
		{"new-note", true, xmfile.PatternRow{{Flags: 0x1b, Note: 61, Instrument: 2, Effect: 0x14, EffectParameter: 1}}, [6]int{-8}},
	} {
		t.Run(test.name, func(t *testing.T) {
			first := xmfile.InstrumentHeader{VolumeFadeout: 4096}
			if test.envelope {
				first.VolFlags, first.VolPoints = xmfile.EnvelopeFlagEnabled, 2
				first.VolEnv[0] = xmfile.EnvPoint{Y: 64}
				first.VolEnv[1] = xmfile.EnvPoint{X: 32, Y: 64}
			}

			banks := []xmfile.InstrumentHeader{first, {}}
			for slot, value := range []byte{64, 192} {
				banks[slot].Samples = []xmfile.SampleHeader{{Length: 4, Volume: 64, Panning: 128, Flags: xmfile.SampleFlags(xmfile.SampleLoopModeEnabled), LoopLength: 4, SampleData: []byte{value, value, value, value}}}
			}

			player := xmTestPlayer(t, xmfile.HeaderFlagLinearSlides, banks, []xmfile.PatternRow{
				{{Flags: 3, Note: 49, Instrument: 1}}, test.row, {{}},
			})
			const tickFrames = 512
			out := sampler.NewSampler(tickFrames*50, 2, 1, nil)
			out.Stereo = &mixing.StereoMixer{}
			const reference volume.Volume = 0.5 * (48.0 / 128) * 0.5
			previous := reference
			for tick := range 9 {
				if err := player.Tick(out); err != nil {
					t.Fatal(err)
				}

				want := reference
				if tick >= 3 {
					want *= volume.Volume(test.levels[tick-3]) / 8
				}

				if got := out.Stereo.Frames[tickFrames-1][0]; got != want {
					t.Fatalf("tick %d: got %g, want %g",
						tick-3,
						got,
						want)
				}

				if got := out.Stereo.Frames[tickFrames/2-1][0]; previous > want && want > 0 && got != (previous+want)/2 {
					t.Fatalf("tick %d: halfway gain %g, want %g",
						tick-3,
						got,
						(previous+want)/2)
				}

				previous = want
			}
		})
	}
}

func TestXMGlissando(t *testing.T) {
	rows := []xmfile.PatternRow{
		{{Flags: 0x1b, Note: 49, Instrument: 1, Effect: 14, EffectParameter: 0x31}},
		{{Flags: 0x19, Note: 56, Effect: 3, EffectParameter: 6}},
		{{Flags: 0x18, Effect: 3}},
		{{Flags: 0x18, Effect: 3}},
		{{Flags: 0x18, Effect: 14, EffectParameter: 0x30}},
		{{Flags: 0x18, Effect: 3}},
	}
	samples := []xmfile.SampleHeader{{Length: 8192, Volume: 64, Panning: 128, SampleData: make([]byte, 8192)}}
	amiga := xmPitchPlayer(t, 0, samples, rows)
	linear := xmPitchPlayer(t, xmfile.HeaderFlagLinearSlides, samples, rows)
	periods := []period.Amiga{1712, 1712, 1712, 1712, 1712, 1712, 1712, 1616, 1616, 1616, 1616, 1524, 1568, 1568, 1568, 1568, 1544, 1520}
	offsets := []int{0, 0, 0, 0, 0, 64, 64, 64, 64, 64, 128, 128, 144, 144, 144, 144, 168, 192}
	for tick, offset := range offsets {
		if err := amiga.Advance(); err != nil {
			t.Fatal(err)
		}

		if err := linear.Advance(); err != nil {
			t.Fatal(err)
		}

		amigaPitch, err := amiga.(interface {
			GetChannelPeriod(index.Channel) (period.Amiga, error)
		}).GetChannelPeriod(0)
		if err != nil || amigaPitch != periods[tick] {
			t.Fatalf("tick %d: Amiga %d, want %d (%v)",
				tick,
				amigaPitch,
				periods[tick],
				err)
		}

		linearPitch, err := linear.(interface {
			GetChannelPeriod(index.Channel) (period.Linear, error)
		}).GetChannelPeriod(0)
		if err != nil || int(linearPitch.Finetune) != 60*64+offset {
			t.Fatalf("tick %d: linear %v, want +%d (%v)",
				tick,
				linearPitch,
				offset,
				err)
		}
	}
}

func TestXMTunedEffects(t *testing.T) {
	samples := []xmfile.SampleHeader{
		{Length: 16384, Volume: 64, Panning: 128, RelativeNoteNumber: 12, SampleData: make([]byte, 16384)},
		{Length: 16384, Volume: 64, Panning: 128, RelativeNoteNumber: -12, SampleData: make([]byte, 16384)},
	}

	player := xmPitchPlayer(t, 0, samples, []xmfile.PatternRow{
		{{Flags: 27, Note: 49, Instrument: 1, Effect: 14, EffectParameter: 0x5c}},
		{{Flags: 24, EffectParameter: 0x37}},
		{{Flags: 27, Note: 51, Instrument: 1, Effect: 3, EffectParameter: 0x40}},
		{{Flags: 1, Note: 49}},
		{{Flags: 1, Note: 51}},
	})
	channel := player.(interface {
		GetChannelPeriod(index.Channel) (period.Amiga, error)
	})
	for tick, want := range []period.Amiga{832, 832, 832, 832, 555, 699, 832, 741, 741, 856, 856, 856, 3048, 3048, 3048} {
		if err := player.Advance(); err != nil {
			t.Fatal(err)
		}

		if got, err := channel.GetChannelPeriod(0); err != nil || got != want {
			t.Fatalf("tick %d: got %d, want %d (%v)",
				tick,
				got,
				want,
				err)
		}
	}
}

func TestXMLinearChannelFinetune(t *testing.T) {
	sample := xmfile.SampleHeader{Length: 8192, Volume: 64, Panning: 128, Finetune: -1, SampleData: make([]byte, 8192)}
	player := xmPitchPlayer(t, xmfile.HeaderFlagLinearSlides, []xmfile.SampleHeader{sample}, []xmfile.PatternRow{
		{{Flags: 0x1b, Note: 49, Instrument: 1, Effect: 14, EffectParameter: 0x5c}, {Flags: 3, Note: 49, Instrument: 1}},
		{{Flags: 0x18, EffectParameter: 0x37}, {Flags: 0x18, Effect: 14, EffectParameter: 0x50}},
		{{Flags: 1, Note: 49}, {}},
	})
	channel := player.(interface {
		GetChannelPeriod(index.Channel) (period.Linear, error)
	})
	const root = 60 * 64
	for tick, offset := range []int{32, 32, 32, 32, 32 + 7*64, 32 + 3*64, -4, -4, -4} {
		if err := player.Advance(); err != nil {
			t.Fatal(err)
		}

		for ch, want := range []int{root + offset, root - 4} {
			if got, err := channel.GetChannelPeriod(index.Channel(ch)); err != nil || int(got.Finetune) != want {
				t.Fatalf("tick %d channel %d: got %v, want %d (%v)",
					tick,
					ch,
					got,
					want,
					err)
			}
		}
	}
}

func TestXMStereoPlanes(t *testing.T) {
	for _, width := range []int{1, 2} {
		stride := uint32(2 * width)
		sample := xmfile.SampleHeader{Length: 3 * stride, LoopStart: stride, LoopLength: 2 * stride, Flags: xmfile.SampleFlagStereo | 1}
		if width == 2 {
			sample.Flags |= xmfile.SampleFlag16Bit
		}

		for _, value := range []byte{64, 0, 32, 0, 192, 0} {
			if width == 2 {
				sample.SampleData = append(sample.SampleData, 0)
			}

			sample.SampleData = append(sample.SampleData, value)
		}

		header := xmfile.InstrumentHeader{Samples: []xmfile.SampleHeader{sample}}
		for _, native := range []bool{false, true} {
			features := []feature.Feature{feature.PreConvertSamples{Enabled: native, DesiredFormat: pcm.SampleDataFormatNative}}
			voices, _, err := convertXMInstrumentToInstrument(&header, xmPeriod.LinearConverter, true, features)
			if err != nil {
				t.Fatal(err)
			}

			payload := voices[0].Inst.(*instrument.PCM[xmVolume.XmVolume, xmVolume.XmVolume, xmPan.Panning])
			reader := pcm.NewFrameReader(payload.Sample)
			for frame, want := range [][2]volume.Volume{{.5, 0}, {0, -.5}, {.25, 0}, {0, -.5}} {
				pos, wrapped := payload.Loop.CalcPos(frame, payload.Sample.Length())
				got, err := reader.ReadFrame(pos)
				if err != nil || wrapped != (frame == 3) || got.Channels != 2 || got.Get(0) != want[0] || got.Get(1) != want[1] {
					t.Fatalf("width %d native %t frame %d: %v, %v",
						width,
						native,
						frame,
						got,
						err)
				}
			}
		}
	}
}

func TestModuleHeaderToHeaderNil(t *testing.T) {
	if _, err := moduleHeaderToHeader(nil, false); err == nil {
		t.Fatalf("expected error when module header is nil")
	}
}

func TestConvertXMInstrumentToInstrumentNil(t *testing.T) {
	if _, _, err := convertXMInstrumentToInstrument[period.Amiga](nil, xmPeriod.AmigaConverter, false, nil); err == nil {
		t.Fatalf("expected error when instrument is nil")
	}
}

func TestXMMalformedEnvelope(t *testing.T) {
	flags := xmfile.EnvelopeFlagEnabled | xmfile.EnvelopeFlagLoopEnabled
	points := []xmfile.EnvPoint{{X: 7, Y: 84}, {X: 300}, {X: 75}, {X: 271}}
	env := xmEnvelope[xmVolume.XmVolume](points, 255, flags, 2, 10, 0, 1)
	if len(env.Values) != 4 || env.Values[0].Pos != 0 || env.Values[0].Y != 64 || env.Values[1].Length != 31 || env.Values[2].Pos != 331 || env.Length != 331 || env.Loop.Enabled() {
		t.Fatalf("malformed envelope: %+v",
			env)
	}

	empty := xmEnvelope[xmVolume.XmVolume](points, 0, flags, 0, 0, 0, 1)
	if empty.Enabled || empty.Loop.Enabled() || empty.Length != 0 {
		t.Fatalf("empty envelope: %+v",
			empty)
	}
}

func TestXMEnvelopeNodeTicks(t *testing.T) {
	flags := xmfile.EnvelopeFlagEnabled | xmfile.EnvelopeFlagLoopEnabled | xmfile.EnvelopeFlagSustainEnabled
	inst := xmfile.InstrumentHeader{VolFlags: flags, PanFlags: flags, VolPoints: 3, PanPoints: 2, VolLoopStartPoint: 1, VolLoopEndPoint: 2, VolSustainPoint: 1, PanSustainPoint: 1, PanLoopEndPoint: 10, Samples: []xmfile.SampleHeader{{Length: 1, SampleData: []byte{1}}}}
	inst.VolEnv[1].X, inst.VolEnv[2].X = 8, 20
	inst.PanEnv[1] = xmfile.EnvPoint{X: 8, Y: 32}
	samples, _, err := convertXMInstrumentToInstrument(&inst, xmPeriod.AmigaConverter, false, nil)
	if err != nil {
		t.Fatal(err)
	}

	payload := samples[0].Inst.(*instrument.PCM[xmVolume.XmVolume, xmVolume.XmVolume, xmPan.Panning])
	env := payload.VolEnv
	for tick, want := range map[int]int{0: 0, 8: 8, 19: 19, 20: 8, 21: 9} {
		if got, _ := env.Loop.CalcPos(tick, env.Length); got != want {
			t.Fatalf("tick %d: got %d want %d",
				tick,
				got,
				want)
		}
	}

	if got, _ := env.Sustain.CalcPos(100, env.Length); got != 8 {
		t.Fatalf("sustain at %d",
			got)
	}

	if pan := payload.PanEnv; len(pan.Values) != 2 || pan.Values[1].Y != 128 || pan.Loop.Enabled() || !pan.Sustain.Enabled() {
		t.Fatalf("pan: %+v",
			pan)
	}

	inst.PanPoints, inst.PanLoopStartPoint, inst.PanLoopEndPoint = 4, 1, 3
	inst.PanEnv[2], inst.PanEnv[3] = xmfile.EnvPoint{X: 12, Y: 16}, xmfile.EnvPoint{X: 28, Y: 64}
	for _, count := range []uint8{0, 3} {
		inst.VolPoints = count
		samples, _, err := convertXMInstrumentToInstrument(&inst, xmPeriod.AmigaConverter, false, nil)
		if err != nil {
			t.Fatal(err)
		}

		payload := samples[0].Inst.(*instrument.PCM[xmVolume.XmVolume, xmVolume.XmVolume, xmPan.Panning])
		pan, vol := payload.PanEnv, payload.VolEnv
		if !pan.Enabled || len(pan.Values) != 4 || pan.Length != 28 || pan.Values[3].Y != 255 || vol.Enabled != (count != 0) || len(vol.Values) != int(count) {
			t.Fatalf("pan and volume counts: %+v %+v",
				pan,
				vol)
		}

		if tick, _ := pan.Loop.CalcPos(28, pan.Length); tick != 8 || count != 0 && vol.Length != 20 {
			t.Fatalf("pan loop tick %d, volume length %d",
				tick,
				vol.Length)
		}
	}
}

func TestXM16BitLoopBounds(t *testing.T) {
	config := voice.VoiceConfig[period.Linear, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPan.Panning]{
		PC:            xmPeriod.LinearConverter,
		InitialVolume: 64,
		InitialMixing: 64,
	}

	for _, bounds := range [][2]uint32{
		{2, 6},
		{2, 0xffffffff},
		{8, 4},
		{2, 0},
	} {
		header := xmfile.InstrumentHeader{Samples: []xmfile.SampleHeader{{Length: 8, Volume: 64, Flags: 0x11, LoopStart: bounds[0], LoopLength: bounds[1], SampleData: []byte{0, 1, 0, 2, 0, 3, 0, 4}}}}
		samples, _, err := convertXMInstrumentToInstrument(&header, xmPeriod.LinearConverter, true, nil)
		if err != nil {
			t.Fatal(err)
		}

		current := xmVoice.New(config)
		if err := current.Setup(samples[0]); err != nil {
			t.Fatal(err)
		}

		current.Attack()
		scalar := current.(voice.RenderSampler[period.Linear])
		source, _, ok := current.(interface {
			PrepareMonoVoice() (mixing.MonoSource, mixing.MonoStage, bool)
		}).PrepareMonoVoice()
		if !ok || !source.SupportsMono() {
			t.Fatal("expected mono block source")
		}

		var dst [5]volume.Volume
		source.RenderMono(dst[:], sampling.Pos{Pos: 3}, 1)
		for idx, frame := range []int{3, 1, 2, 3, 1} {
			want := scalar.GetSample(sampling.Pos{Pos: frame}).Get(0)
			if idx > 0 && (bounds[0] == 8 || bounds[1] == 0) {
				want = 0
			}

			if got := scalar.GetSample(sampling.Pos{Pos: 3 + idx}).Get(0); got != want || dst[idx] != want || idx == 0 && got == 0 {
				t.Fatalf("%v frame %d: scalar %v block %v want %v",
					bounds,
					idx,
					got,
					dst,
					want)
			}
		}
	}
}

func TestXMLoopAndFadeRelease(t *testing.T) {
	config := voice.VoiceConfig[period.Linear, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPan.Panning]{PC: xmPeriod.LinearConverter, InitialVolume: 64, InitialMixing: 64}
	for _, mode := range []xmfile.SampleLoopMode{xmfile.SampleLoopModeEnabled, xmfile.SampleLoopModePingPong} {
		foreground := xmVoice.New(config)
		for _, rate := range []uint16{1024, 0} {
			header := xmfile.InstrumentHeader{
				VolFlags:      xmfile.EnvelopeFlagEnabled,
				VolPoints:     2,
				VolumeFadeout: rate,
				Samples: []xmfile.SampleHeader{
					{
						Length:     6,
						Volume:     64,
						Flags:      xmfile.SampleFlags(mode),
						LoopStart:  1,
						LoopLength: 3,
						SampleData: []byte{8, 16, 32, 64, 0, 0},
					},
				},
			}

			header.VolEnv[0], header.VolEnv[1] = xmfile.EnvPoint{Y: 64}, xmfile.EnvPoint{X: 2, Y: 64}
			samples, _, err := convertXMInstrumentToInstrument(&header, xmPeriod.LinearConverter, true, nil)
			if err != nil {
				t.Fatal(err)
			}

			if err := foreground.Setup(samples[0]); err != nil {
				t.Fatal(err)
			}

			foreground.Attack()
			for range 40 {
				if err := foreground.Tick(); err != nil {
					t.Fatal(err)
				}
			}

			held := foreground.(voice.RenderSampler[period.Linear])
			background := foreground.Clone(true).(voice.RenderSampler[period.Linear])
			background.Release()
			for tick := range 33 {
				gain := 1 - volume.Volume(tick)*volume.Volume(rate)/32768
				if held.GetFinalVolume() != 1 || background.GetFinalVolume() != gain {
					t.Fatalf("mode %d rate %d tick %d: held %v released %v want %v",
						mode,
						rate,
						tick,
						held.GetFinalVolume(),
						background.GetFinalVolume(),
						gain)
				}

				pos := 7 + tick
				index := 1 + (pos-1)%3
				if mode == xmfile.SampleLoopModePingPong && (pos-1)%6 >= 3 {
					index = 4 - index
				}

				control := held.GetSample(sampling.Pos{Pos: index})
				got := background.GetSample(sampling.Pos{Pos: pos})
				if control.StaticMatrix[0] == 0 || got != control.Apply(gain) {
					t.Fatalf("mode %d tick %d at %d: got %v want %v",
						mode,
						tick,
						pos,
						got,
						control.Apply(gain))
				}

				if err := background.Tick(); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

func TestXMMixProfiles(t *testing.T) {
	for writer, want := range map[string]panning.MixProfile{
		"FastTracker v2.00":    panning.CompatibleFT2,
		"Fasttracker II clone": panning.CompatibleFT2,
		"OpenMPT 1.22.07.18":   panning.Compatible,
		"OpenMPT 1.22.07.19":   panning.CompatibleFT2,
		"ModPlug Tracker":      panning.Original,
		"MilkyTracker":         panning.Compatible,
		"MilkyTracker 0.90.87": panning.CompatibleFT2,
		"MadTracker 2.0":       panning.Compatible,
	} {
		var file xmfile.File
		copy(file.Head.TrackerName[:], writer)
		data, err := convertXmFileToTypedSong[period.Amiga](&file, nil, false)
		if err != nil || data.GetMixProfile() != want {
			t.Fatal(writer, want, err)
		}
	}
}

func TestXMWriterRamp(t *testing.T) {
	for _, rate := range []int{44100, 48000} {
		for _, test := range []struct {
			writer   string
			version  uint16
			disabled bool
			smooth   bool
		}{
			{"FastTracker v2.00", 0x0103, false, false},
			{"FastTracker v2.00", 0x0104, false, true},
			{"FastTracker v2.00", 0x0104, true, false},
			{"Fasttracker II clone", 0x0104, false, true},
			{"MilkyTracker 0.90.87", 0x0104, false, false},
			{"OpenMPT 1.32.00.11", 0x0104, false, false},
		} {
			var file xmfile.File
			file.Head.VersionNumber, file.Head.SongLength, file.Head.NumChannels = test.version, 1, 1
			file.Head.DefaultSpeed, file.Head.DefaultTempo = 3, 125
			copy(file.Head.TrackerName[:], test.writer)
			raw := make([]byte, 8192)
			for index := range raw {
				raw[index] = 64
			}

			sample := xmfile.SampleHeader{Length: uint32(len(raw)), Volume: 64, Panning: 128, SampleData: raw}
			file.Instruments = []xmfile.InstrumentHeader{{Samples: []xmfile.SampleHeader{sample}}}
			file.Patterns = []xmfile.Pattern{{Data: []xmfile.PatternRow{{{Flags: 3, Note: 49, Instrument: 1}}}}}
			data, err := convertXmFileToSong(&file, nil)
			if err != nil {
				t.Fatal(err)
			}

			player, err := machine.NewMachine(data, settings.UserSettings{DisableFT2Ramping: test.disabled})
			if err != nil {
				t.Fatal(err)
			}

			out := sampler.NewSampler(rate, 2, 1, nil)
			out.Stereo = &mixing.StereoMixer{}
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			length := mixing.RampSamples(rate, true)
			if test.smooth {
				length = (rate + 100) / 200
			}

			frames := out.Stereo.Frames
			if frames[length] == (mixing.StereoFrame{}) || frames[length] != frames[length+8] || frames[length-2] == frames[length] {
				t.Fatalf("%+v at %d Hz: expected %d frames, got %v",
					test,
					rate,
					length,
					frames[length-2:length+2])
			}
		}
	}
}

func TestXMOriginalWriterAttack(t *testing.T) {
	for _, writer := range []string{"ModPlug Tracker", "FastTracker v 2.00"} {
		var file xmfile.File
		file.Head.SongLength, file.Head.NumChannels = 1, 1
		file.Head.DefaultSpeed, file.Head.DefaultTempo = 3, 125
		copy(file.Head.TrackerName[:], writer)
		raw := make([]byte, 8192)
		for index := range raw {
			raw[index] = 64
		}

		sample := xmfile.SampleHeader{Length: uint32(len(raw)), Volume: 64, Panning: 128, SampleData: raw}
		file.Instruments = []xmfile.InstrumentHeader{{Samples: []xmfile.SampleHeader{sample}}}
		file.Patterns = []xmfile.Pattern{{Data: []xmfile.PatternRow{{{Flags: 3, Note: 49, Instrument: 1}}}}}
		render := func(duration uint16) []mixing.StereoFrame {
			t.Helper()
			props := common.OpenMPTProperties{InstrumentRampUp: []uint16{duration}}
			data, err := convertXmFileToSong(&file, nil, props)
			if err != nil {
				t.Fatal(err)
			}

			player, err := machine.NewMachine(data, settings.UserSettings{})
			if err != nil {
				t.Fatal(err)
			}

			out := sampler.NewSampler(48000, 2, 1, nil)
			out.Stereo = &mixing.StereoMixer{}
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			return out.Stereo.Frames
		}

		plain, attack := render(0), render(1000)
		for lane := range 2 {
			if plain[239][lane] <= 0 || math.Abs(float64(attack[239][lane]*2-plain[239][lane])) > 1e-6 || attack[479][lane] != plain[479][lane] {
				t.Fatalf("%s lane %d: midpoint %v, end %v, plain %v", writer, lane, attack[239], attack[479], plain[239])
			}
		}
	}
}

func TestXMSampleTuning(t *testing.T) {
	var file xmfile.File
	var header xmfile.InstrumentHeader
	header.Samples = []xmfile.SampleHeader{
		{Length: 1, SampleData: []byte{1}, Finetune: 7},
		{Length: 1, SampleData: []byte{1}, RelativeNoteNumber: 12, Finetune: 64},
	}

	header.SampleNumber[49] = 1
	file.Instruments = []xmfile.InstrumentHeader{header}
	for _, writer := range []string{"FastTracker v2.00", "OpenMPT 1.22.07.18", "OpenMPT 1.22.07.19"} {
		copy(file.Head.TrackerName[:], writer)
		data, err := convertXmFileToTypedSong[period.Amiga](&file, nil, false)
		if err != nil {
			t.Fatal(err)
		}

		first, _ := data.GetInstrument(1, 48)
		second, _ := data.GetInstrument(1, 49)
		if extra, _ := data.GetInstrument(2, 48); extra != nil {
			t.Fatal("second sample exposed as a separate instrument")
		}

		if invalid, _ := data.GetInstrument(1, 96); invalid != nil {
			t.Fatal("key outside the XM keyboard selected a sample")
		}

		want := 1712
		if writer == "OpenMPT 1.22.07.18" {
			want = 1706
		}

		if first == second || first.GetSampleRate() != data.MS.PeriodConverter.GetFrequency(period.Amiga(want)) || second.GetSampleRate() != data.MS.PeriodConverter.GetFrequency(832) {
			t.Fatalf("%s: mapped C-4 rates %v, %v",
				writer,
				first.GetSampleRate(),
				second.GetSampleRate())
		}
	}
}

func TestXMArpeggioWriter(t *testing.T) {
	for writer, want := range map[string]bool{
		"MadTracker 2.0\x00extra": true,
		"Skale Tracker\x00":       true,
		"Sk@le Tracker":           true,
		"FastTracker v2.00":       false,
		"MilkyTracker 1.04":       false,
		"":                        false,
	} {
		if conventionalArpeggio(writer) != want {
			t.Fatalf("unexpected arpeggio mode for %q",
				writer)
		}
	}
}

func TestXMInstrumentVolumeClampAndVibrato(t *testing.T) {
	inst := &xmfile.InstrumentHeader{
		SamplesCount: 1,
		VibratoDepth: 64,
		VibratoRate:  1,
		Samples: []xmfile.SampleHeader{{
			Length:             1,
			Volume:             0x80, // over max, should clamp to 0x40
			Finetune:           0,
			Flags:              0,
			Panning:            0x40,
			RelativeNoteNumber: 0,
			SampleData:         []byte{0},
		}},
	}

	samplesLinear, _, err := convertXMInstrumentToInstrument(inst, xmPeriod.LinearConverter, true, nil)
	if err != nil {
		t.Fatalf("unexpected error converting instrument (linear): %v", err)
	}

	if len(samplesLinear) != 1 {
		t.Fatalf("expected 1 sample, got %d", len(samplesLinear))
	}

	if got := samplesLinear[0].Static.Volume; got != xmVolume.XmVolume(0x40) {
		t.Fatalf("expected volume clamp to 0x40, got %v", got)
	}

	if got := samplesLinear[0].Static.AutoVibrato; got.Depth != 64 || got.PC == nil || got.Rate != 1 || !got.Enabled {
		t.Fatalf("linear vibrato: %+v", got)
	}

	inst.VibratoType, inst.VibratoRate = 1, 0
	samplesAmiga, _, err := convertXMInstrumentToInstrument(inst, xmPeriod.AmigaConverter, false, nil)
	if err != nil {
		t.Fatalf("unexpected error converting instrument (amiga): %v", err)
	}

	if got := samplesAmiga[0].Static.AutoVibrato; got.Depth != 64 || got.PC == nil || got.Rate != 0 || !got.Enabled || got.WaveformSelection != 2 {
		t.Fatalf("zero-rate Amiga square: %+v", got)
	}
}
