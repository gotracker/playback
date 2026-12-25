package load

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"slices"
	"testing"
	"time"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	itblock "github.com/gotracker/goaudiofile/music/tracked/it/block"
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/format/common"
	itChannel "github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/format/it/layout"
	itPanning "github.com/gotracker/playback/format/it/panning"
	itPeriod "github.com/gotracker/playback/format/it/period"
	itSettings "github.com/gotracker/playback/format/it/settings"
	itVoice "github.com/gotracker/playback/format/it/voice"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/output"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/envelope"
	"github.com/gotracker/playback/voice/mixer"
)

func init() {
	machine.RegisterMachine(itSettings.GetMachineSettings[period.Amiga]())
	machine.RegisterMachine(itSettings.GetMachineSettings[period.Hertz]())
	machine.RegisterMachine(itSettings.GetMachineSettings[period.Linear]())
}

func TestITPitchMode(t *testing.T) {
	for _, test := range []struct {
		writer uint16
		stamp  uint32
		want   any
	}{
		{0x0214, 0, itSettings.GetMachineSettings[period.Hertz]()},
		{0x5129, 0, itSettings.GetMachineSettings[period.Amiga]()},
		{0x5130, 0, itSettings.GetMachineSettings[period.Hertz]()},
		{0x5130, 0x35, itSettings.GetMachineSettings[period.Amiga]()},
		{0x5130, 0x36, itSettings.GetMachineSettings[period.Hertz]()},
		{0x1051, 0, itSettings.GetMachineSettings[period.Amiga]()},
		{0x1fff, 5000, itSettings.GetMachineSettings[period.Hertz]()},
	} {
		var file itfile.File
		file.Head.TrackerVersion = test.writer
		binary.LittleEndian.PutUint32(file.Head.Reserved3C[:], test.stamp)
		data, err := convertItFileToSong(&file, nil, nil)
		if err != nil || data.GetMachineSettings() != test.want {
			t.Errorf("writer %04x stamp %d: got %T (%v), want %T",
				test.writer,
				test.stamp,
				data,
				err,
				test.want)
		}
	}
}

func TestITLegacyLinearMode(t *testing.T) {
	for _, test := range []struct {
		writer uint16
		compat uint16
		stamp  uint32
		legacy bool
	}{
		{0x0217, 0x0200, 0, true},
		{0x0217, 0x0214, 0, false},
		{0x0217, 0x0200, 1, false},
		{0x0216, 0x0216, 0, false},
		{0x0214, 0x0200, 0, false},
		{0x5123, 0x0214, 0, true},
		{0x5124, 0x0214, 0, false},
		{0x1051, 0x0214, 0, true},
		{0x1fff, 0x0214, 5000, false},
	} {
		var file itfile.File
		file.Head.Flags = itfile.IMPMFlagLinearSlides
		file.Head.TrackerVersion, file.Head.TrackerCompatVersion = test.writer, test.compat
		file.Head.ChannelPan[63] = 0xff
		binary.LittleEndian.PutUint32(file.Head.Reserved3C[:], test.stamp)
		data, err := convertItFileToSong(&file, nil, nil)
		if err != nil {
			t.Fatal(err)
		}

		if !test.legacy {
			ms, ok := data.GetMachineSettings().(*settings.MachineSettings[period.Hertz, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
			if !ok || ms == itSettings.GetMachineSettings[period.Hertz]() || ms.PeriodConverter != (itPeriod.LinearHertzConverter{}) {
				t.Errorf("writer %04x compat %04x stamp %d: missing linear Hertz converter",
					test.writer,
					test.compat,
					test.stamp)
			}

			continue
		}

		ms, ok := data.GetMachineSettings().(*settings.MachineSettings[period.Amiga, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
		want := itPeriod.LegacyLinearConverter{ModPlug: test.writer == 0x0217}
		if !ok || ms == itSettings.GetMachineSettings[period.Amiga]() || ms.PeriodConverter != want {
			t.Errorf("writer %04x: missing per-song legacy linear converter",
				test.writer)
		}
	}
}

func itPitchPlayer(t *testing.T, file *itfile.File, rows uint16, pattern []byte) machine.MachineTicker {
	t.Helper()
	return itPitchPlayerWithNNA(t, file, rows, pattern, true)
}

func itPitchPlayerWithNNA(t *testing.T, file *itfile.File, rows uint16, pattern []byte, enableNNA bool) machine.MachineTicker {
	t.Helper()
	file.Head.OrderCount, file.Head.PatternCount = 1, 1
	file.Head.InitialSpeed, file.Head.InitialTempo = 3, 125
	file.Head.GlobalVolume, file.Head.MixingVolume, file.Head.ChannelVol[0] = 128, 64, 64
	file.Head.TrackerCompatVersion = 0x214
	file.OrderList = []uint8{0}
	file.Patterns = []itfile.PackedPattern{{Length: uint16(len(pattern)), Rows: rows, Data: pattern}}
	data, err := convertItFileToSong(file, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	var user settings.UserSettings
	user.Reset()
	user.EnableNewNoteActions = enableNNA
	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	return player
}

func itConstantSample(value byte) itfile.FullSample {
	data := bytes.Repeat([]byte{value}, 16384)
	return itfile.FullSample{
		Header: itfile.Sample{Flags: itfile.SampleFlagSampleExists, Length: uint32(len(data)), ConvertFlags: 1, GlobalVolume: 64, Volume: 64, C5Speed: 8363},
		Data:   data,
	}
}

func TestITModPlugBackgroundVoices(t *testing.T) {
	var file itfile.File
	file.Head.Flags = itfile.IMPMFlagUseInstruments | itfile.IMPMFlagLinearSlides
	file.Head.TrackerVersion = 0x5116
	file.Samples = []itfile.FullSample{itConstantSample(64)}
	inst := &itfile.IMPIInstrument{GlobalVolume: 128, NewNoteAction: itfile.NewNoteActionContinue}
	inst.NoteSampleKeyboard[60] = itfile.NoteSample{Note: 60, Sample: 1}
	file.Instruments = []itfile.IMPIIntf{inst}
	player := itPitchPlayer(t, &file, 4, bytes.Repeat([]byte{0x81, 3, 60, 1, 0}, 4))
	out := sampler.NewSampler(44100, 2, 1, nil)
	out.Stereo = &mixing.StereoMixer{}
	for range 10 {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}
	}

	voices := player.(machine.VoiceController)
	active := 0
	for slot := range voices.VoiceSlots() {
		if _, playing := voices.VoiceAt(slot); playing {
			active++
		}
	}

	if voices.VoiceSlots() != 256 || active != 4 {
		t.Fatalf("got %d active voices in %d slots, want 4 in 256",
			active,
			voices.VoiceSlots())
	}
}

func TestITModPlugPortaActions(t *testing.T) {
	var file itfile.File
	file.Head.Flags = itfile.IMPMFlagUseInstruments | itfile.IMPMFlagLinearSlides | itfile.IMPMFlagStereo
	file.Head.TrackerVersion = 0x5116
	file.Samples = []itfile.FullSample{itConstantSample(64), itConstantSample(32)}
	for sample := byte(1); sample <= 2; sample++ {
		inst := &itfile.IMPIInstrument{GlobalVolume: 128, DefaultPan: 32, NewNoteAction: itfile.NewNoteActionContinue, PitchPanCenter: 60, PitchPanSeparation: -8}
		for _, key := range []itfile.Note{60, 72} {
			inst.NoteSampleKeyboard[key] = itfile.NoteSample{Note: key, Sample: sample}
		}

		file.Instruments = append(file.Instruments, inst)
	}

	player := itPitchPlayer(t, &file, 4, []byte{
		0x81, 3, 60, 1, 0,
		0x81, 11, 72, 1, 7, 4, 0,
		0x81, 11, 60, 2, 7, 0xff, 0,
		0x81, 9, 254, 7, 4, 0,
	})
	out := sampler.NewSampler(44100, 2, 1, nil)
	out.Stereo = &mixing.StereoMixer{}
	voices := player.(machine.VoiceController)
	var outgoing mixing.StereoFrame
	for row := range 4 {
		for range 3 {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}
		}

		last := out.Stereo.Frames[len(out.Stereo.Frames)-1]
		if row == 1 {
			if last[0] <= last[1] {
				t.Fatalf("negative separation did not follow the destination key: %v",
					last)
			}

			outgoing = last
		}

		if row == 2 {
			for range 3 * len(out.Stereo.Frames) {
				for lane := range outgoing {
					units := int(outgoing[lane] * mixing.MixScale)
					outgoing[lane] -= volume.Volume((units+255)/256) / mixing.MixScale
				}
			}

			want := mixing.StereoFrame{0.0625 + outgoing[0], 0.0625 + outgoing[1]}
			if _, playing := voices.VoiceAt(1); playing || last != want {
				t.Fatalf("sample swap: extra voice %t, levels %v",
					playing,
					last)
			}
		}

		if row == 3 && last != (mixing.StereoFrame{}) {
			t.Fatalf("G04 discarded the cut: %v",
				last)
		}
	}
}

func TestITModPlugVibrato(t *testing.T) {
	for _, test := range []struct {
		writer uint16
		want   [4]int
	}{
		{0x5116, [4]int{-7, -5, 0, 5}},
		{0x0216, [4]int{5, 8, 5, 0}},
	} {
		var file itfile.File
		file.Head.Flags, file.Head.TrackerVersion = itfile.IMPMFlagLinearSlides, test.writer
		file.Head.SampleCount = 1
		file.Samples = []itfile.FullSample{itConstantSample(64)}
		player := itPitchPlayer(t, &file, 1, []byte{0x81, 3, 60, 1, 0})
		channel := player.(interface {
			GetNextChannelWavetableValue(index.Channel, int, float32, machine.Oscillator) (float32, error)
		})
		for tick, want := range test.want {
			got, err := channel.GetNextChannelWavetableValue(0, 8, 8, machine.OscillatorVibrato)
			if err != nil || int(got) != want {
				t.Fatalf("writer %04x tick %d: %g, want %d (%v)",
					test.writer,
					tick,
					got,
					want,
					err)
			}
		}
	}
}

func TestITRepeatedPanRamp(t *testing.T) {
	var file itfile.File
	file.Head.Flags = itfile.IMPMFlagUseInstruments | itfile.IMPMFlagStereo
	file.Samples = []itfile.FullSample{itConstantSample(64)}
	inst := &itfile.IMPIInstrument{GlobalVolume: 128, DefaultPan: 32}
	inst.NoteSampleKeyboard[60] = itfile.NoteSample{Note: 60, Sample: 1}
	env := &inst.VolumeEnvelope
	env.Flags, env.Count = itfile.EnvelopeFlagEnvelopeOn, 2
	env.NodePoints[0].Y, env.NodePoints[1].Tick = 64, 8
	file.Instruments = []itfile.IMPIIntf{inst}
	player := itPitchPlayer(t, &file, 2, []byte{0x81, 3, 60, 1, 0, 0x81, 8, 'X' - '@', 128, 0})
	out := sampler.NewSampler(44100, 2, 1, nil)
	out.Stereo = &mixing.StereoMixer{}
	for tick := range 4 {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		frames := out.Stereo.Frames
		if tick >= 2 && (frames[42][0] == frames[800][0]) != (tick == 3) {
			t.Fatalf("tick %d: late envelope gains %v and %v",
				tick,
				frames[42],
				frames[800])
		}
	}
}

func TestITTimedCutRamp(t *testing.T) {
	var file itfile.File
	file.Head.Flags = itfile.IMPMFlagLinearSlides
	file.Head.TrackerVersion = 0x5116
	file.Head.SampleCount = 1
	file.Samples = []itfile.FullSample{itConstantSample(64)}
	player := itPitchPlayer(t, &file, 1, []byte{0x81, 11, 60, 1, 'S' - '@', 0xc1, 0})
	out := sampler.NewSampler(44100, 2, 1, nil)
	out.Stereo = &mixing.StereoMixer{}
	for range 2 {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}
	}

	frames := out.Stereo.Frames
	const last = -1.0 / 8192
	for lane := range 2 {
		if frames[0][lane] != 998.0/8192 || frames[40][lane] != 23.0/8192 || frames[41][lane] != last || frames[42][lane] != last*255/256 {
			t.Fatalf("lane %d: timed release %g, %g, %g, %g",
				lane,
				frames[0][lane],
				frames[40][lane],
				frames[41][lane],
				frames[42][lane])
		}
	}
}

func TestITSampleModeSlots(t *testing.T) {
	for _, flags := range []itfile.IMPMFlags{0, itfile.IMPMFlagLinearSlides} {
		var file itfile.File
		file.Head.Flags, file.Head.SampleCount = flags, 3
		file.Samples = []itfile.FullSample{itConstantSample(64), {}, itConstantSample(192)}
		player := itPitchPlayer(t, &file, 4, []byte{
			0x81, 3, 60, 1, 0,
			0x81, 3, 60, 2, 0,
			0x81, 3, 60, 3, 0,
			0x81, 3, 60, 1, 0,
		})
		out := sampler.NewSampler(48000, 2, 1, nil)
		out.Stereo = &mixing.StereoMixer{}
		for row, sign := range []volume.Volume{1, 0, -1, 1} {
			for range 3 {
				if err := player.Tick(out); err != nil {
					t.Fatal(err)
				}
			}

			for _, frame := range out.Stereo.Frames {
				if sign == 0 && frame != (mixing.StereoFrame{}) || sign != 0 && frame[0]*sign <= 0 {
					t.Fatalf("flags %x row %d: frame %v, want sign %v",
						flags,
						row,
						frame,
						sign)
				}
			}
		}
	}
}

func TestITSurround(t *testing.T) {
	var file itfile.File
	file.Head.Flags, file.Head.ChannelPan[0] = itfile.IMPMFlagStereo, 100
	file.Samples = []itfile.FullSample{itConstantSample(64)}
	player := itPitchPlayer(t, &file, 7, []byte{
		0x81, 3, 60, 1, 0,
		0x81, 8, 'X' - '@', 128, 0,
		0x81, 8, 'S' - '@', 0x91, 0,
		0x81, 8, 'S' - '@', 0x88, 0,
		0x81, 8, 'S' - '@', 0x91, 0,
		0x81, 8, 'S' - '@', 0x90, 0,
		0x81, 8, 'S' - '@', 0x91, 0,
	})
	out := sampler.NewSampler(48000, 2, 1, nil)
	out.Stereo = &mixing.StereoMixer{}
	for tick := range 21 {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		frame := out.Stereo.Frames[len(out.Stereo.Frames)-1]
		surround := tick/3%2 == 0
		if frame[0] <= 0 || surround && frame[0] != -frame[1] || !surround && frame[1] <= 0 {
			t.Fatalf("tick %d: stereo %v, surround %t",
				tick,
				frame,
				surround)
		}
	}
}

func TestITPanningSlide(t *testing.T) {
	var file itfile.File
	file.Head.Flags, file.Head.ChannelPan[0] = itfile.IMPMFlagStereo, 32
	file.Samples = []itfile.FullSample{itConstantSample(64)}
	player := itPitchPlayer(t, &file, 12, []byte{
		0x81, 11, 60, 1, 'P' - '@', 0x20, 0,
		0x81, 8, 'P' - '@', 0, 0,
		0x81, 8, 'P' - '@', 0x03, 0,
		0x81, 8, 'P' - '@', 0x3f, 0,
		0x81, 8, 'P' - '@', 0xf2, 0,
		0x81, 8, 'P' - '@', 0, 0,
		0x81, 8, 'P' - '@', 0x27, 0,
		0x81, 8, 'P' - '@', 0, 0,
		0x81, 8, 'X' - '@', 3, 0,
		0x81, 8, 'P' - '@', 0xf0, 0,
		0x81, 8, 'X' - '@', 253, 0,
		0x81, 8, 'P' - '@', 0x0f, 0,
	})
	state := player.(interface {
		GetChannelPan(index.Channel) (itPanning.Panning, error)
	})
	for tick, want := range []itPanning.Panning{
		128, 120, 112, 112, 104, 96, 96, 108, 120,
		108, 108, 108, 116, 116, 116, 124, 124, 124,
		124, 124, 124, 124, 124, 124, 3, 3, 3, 3, 0, 0, 253, 253, 253, 253, 256, 256,
	} {
		if err := player.Advance(); err != nil {
			t.Fatal(err)
		}

		if got, err := state.GetChannelPan(0); err != nil || got != want {
			t.Fatalf("tick %d: pan %d, want %d (%v)",
				tick,
				got,
				want,
				err)
		}
	}
}

func TestITFilterPolicy(t *testing.T) {
	render := func(mode, cutoff, resonance byte) []mixing.StereoFrame {
		t.Helper()
		var file itfile.File
		file.Head.Flags, file.Head.ChannelVol[1] = itfile.IMPMFlagUseInstruments|itfile.IMPMFlagStereo, 64
		file.Head.ChannelPan[1] = 64
		file.Samples = []itfile.FullSample{itConstantSample(64)}
		inst := &itfile.IMPIInstrument{GlobalVolume: 128, DefaultPan: 0xa0, InitialFilterCutoff: cutoff, InitialFilterResonance: resonance}
		inst.NoteSampleKeyboard[60] = itfile.NoteSample{Note: 60, Sample: 1}
		file.Instruments = []itfile.IMPIIntf{inst}
		player := itPitchPlayer(t, &file, 3, []byte{
			0x81, 11, 60, 1, 26, 24, 0x82, 11, 60, 1, 26, 80, 0,
			0x81, 8, 19, mode, 0,
			0x81, 3, 60, 1, 0x82, 3, 60, 1, 0,
		})
		out := sampler.NewSampler(48000, 2, 1, nil)
		out.Stereo = &mixing.StereoMixer{}
		for range 7 {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}
		}

		return out.Stereo.Frames
	}

	global, local := render(0x9c, 0, 0), render(0x9d, 0, 0)
	if global[0][0] >= global[0][1] || local[0][0] <= global[0][0] || local[0][1] <= global[0][1] {
		t.Fatalf("expected distinct carried cutoffs and local bypass: %v vs %v",
			global[0],
			local[0])
	}

	for _, pair := range [][2]byte{{0xa0, 0}, {0, 0xb0}, {0xc0, 0x90}} {
		preset := render(0x9d, pair[0], pair[1])
		if !slices.Equal(preset, render(0x9c, pair[0], pair[1])) || slices.Equal(preset, local) || slices.Equal(preset, global) {
			t.Fatalf("incorrect instrument override %x",
				pair)
		}
	}
}

func TestITLegacyOpenCutoff(t *testing.T) {
	render := func(writer uint16, cutoff, resonance byte, envelope bool) [2]mixing.StereoFrame {
		t.Helper()
		var file itfile.File
		file.Head.Flags = itfile.IMPMFlagUseInstruments | itfile.IMPMFlagLinearSlides | itfile.IMPMFlagStereo
		file.Head.TrackerVersion = writer
		file.Samples = []itfile.FullSample{itConstantSample(64)}
		inst := &itfile.IMPIInstrument{GlobalVolume: 128, InitialFilterCutoff: cutoff, InitialFilterResonance: resonance}
		inst.NoteSampleKeyboard[60] = itfile.NoteSample{Note: 60, Sample: 1}
		if envelope {
			inst.PitchEnvelope.Flags = 0x81
			inst.PitchEnvelope.Count = 1
			inst.PitchEnvelope.NodePoints[0].Y = -16
			if resonance == 0x80 {
				inst.PitchEnvelope.NodePoints[0].Y = 32
			}
		}

		file.Instruments = []itfile.IMPIIntf{inst}
		player := itPitchPlayer(t, &file, 2, []byte{0x81, 3, 60, 1, 0, 0x81, 8, 26, 24, 0})
		out := sampler.NewSampler(44100, 2, 1, nil)
		out.Stereo = &mixing.StereoMixer{}
		var starts [2]mixing.StereoFrame
		for tick := range 4 {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			if tick%3 == 0 {
				starts[tick/3] = out.Stereo.Frames[0]
			}
		}

		return starts
	}

	dry := render(0x5116, 0, 0, false)
	opened := render(0x5116, 0xff, 0x8e, false)
	if dry[0] == (mixing.StereoFrame{}) || opened[0] != dry[0] || opened[1] == dry[1] || opened[1] == opened[0] {
		t.Fatalf("expected a dry attack followed by resonant Z18: %v, control %v",
			opened,
			dry)
	}

	if render(0x5116, 0xc0, 0x8e, false)[0] == dry[0] || render(0x5116, 0xff, 0x8e, true)[0] == dry[0] || render(0x5121, 0xff, 0x8e, false)[0] == dry[0] {
		t.Fatal("lower cutoff, filter envelope or newer writer unexpectedly bypassed")
	}

	if render(0x5116, 0xff, 0x80, true)[0] == dry[0] || render(0x5121, 0xff, 0x80, true)[0] != dry[0] {
		t.Fatal("full-scale filter envelope should only bypass for a modern writer")
	}
}

func TestITFilterMacroOnRetrigger(t *testing.T) {
	render := func(initial, next byte, overlap bool) []mixing.StereoFrame {
		t.Helper()
		var file itfile.File
		file.Samples = []itfile.FullSample{itConstantSample(64)}
		player := itPitchPlayerWithNNA(t, &file, 2, []byte{
			0x81, 11, 60, 1, 26, initial, 0,
			0x81, 11, 60, 1, 26, next, 0,
		}, overlap)
		out := sampler.NewSampler(48000, 2, 1, nil)
		out.Stereo = &mixing.StereoMixer{}
		for range 4 {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}
		}

		return out.Stereo.Frames
	}

	dry := render(127, 127, false)
	filtered := render(24, 24, false)
	opened := render(24, 127, false)
	if dry[0] == filtered[0] || !slices.Equal(opened, dry) {
		t.Fatalf("same-note Z7F: dry %v, filtered %v, opened %v",
			dry[0],
			filtered[0],
			opened[0])
	}

	opened, filtered = render(24, 127, true), render(24, 24, true)
	dry, closed := render(127, 127, true), render(127, 24, true)
	for frame := range opened {
		for lane := range 2 {
			opening := opened[frame][lane] - filtered[frame][lane]
			closing := dry[frame][lane] - closed[frame][lane]
			if math.Abs(float64(opening-closing)) > 1e-6 {
				t.Fatalf("frame %d: previous filter leaked into the new attack",
					frame)
			}
		}
	}
}

func TestITMacroFilterMode(t *testing.T) {
	const controls = "F0F00024F0F00130"
	render := func(command string) []mixing.StereoFrame {
		t.Helper()
		var file itfile.File
		file.Head.OrderCount, file.Head.SampleCount, file.Head.PatternCount = 1, 1, 1
		file.Head.InitialSpeed, file.Head.InitialTempo = 1, 125
		file.Head.Flags, file.Head.TrackerCompatVersion = 1, 0x214
		file.Head.GlobalVolume, file.Head.MixingVolume = 128, 64
		file.Head.ChannelVol[0], file.Head.ChannelVol[1], file.Head.ChannelPan[1] = 64, 64, 64
		file.OrderList = []byte{0}
		file.Samples = []itfile.FullSample{itConstantSample(64)}
		pattern := []byte{0x81, 11, 60, 1, 26, 0x80, 0x82, 11, 60, 1, 26, 0x81, 0}
		file.Patterns = []itfile.PackedPattern{{Length: uint16(len(pattern)), Rows: 1, Data: pattern}}
		var macros itChannel.MacroTable
		copy(macros.Fixed[0][:], command)
		copy(macros.Fixed[1][:], controls)
		data, err := convertItFileToSong(&file, nil, &macros)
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

	low := render(controls)
	high := render(controls + "F0F00210")
	if !slices.Equal(high, render("F0F00210"+controls)) || !slices.Equal(low, render(controls+"F0F00210F0F00200")) || !slices.Equal(low, render(controls+"F0F00220")) {
		t.Fatal("mode, cutoff or resonance was not preserved")
	}

	if high[0][0] <= low[0][0] || low[0][1] == 0 {
		t.Fatalf("expected distinct high/low-pass responses: %v, %v",
			high[0],
			low[0])
	}

	for frame := range low {
		if math.Abs(float64(high[frame][1]-low[frame][1])) > 1e-7 {
			t.Fatalf("mode changed right channel at frame %d: %g vs %g",
				frame,
				high[frame][1],
				low[frame][1])
		}
	}
}

func TestITRenderedMacros(t *testing.T) {
	render := func(flags itfile.IMPMFlags, special itfile.IMPMSpecialFlags, table []byte, selected, value byte) []mixing.StereoFrame {
		t.Helper()
		head := itfile.ModuleHeader{IMPM: [4]byte{'I', 'M', 'P', 'M'}, TrackerVersion: 0x214, TrackerCompatVersion: 0x214,
			OrderCount: 1, SampleCount: 1, PatternCount: 1, InitialSpeed: 1, InitialTempo: 125,
			GlobalVolume: 128, MixingVolume: 64, Flags: flags, SpecialFlags: special | 2}
		head.ChannelVol[0] = 64
		sample := itConstantSample(64)
		copy(sample.Header.IMPS[:], "IMPS")
		samplePtr := itfile.ParaPointer32(binary.Size(head) + 1 + 8 + 10 + len(table))
		patternPtr := samplePtr + itfile.ParaPointer32(binary.Size(sample.Header))
		pattern := []byte{0x81, 8, 'S' - '@', 0xf0 | selected, 0, 0x81, 11, 60, 1, 'Z' - '@', value, 0}
		sample.Header.SamplePointer = patternPtr + itfile.ParaPointer32(8+len(pattern))
		var raw bytes.Buffer
		for _, part := range []any{head, byte(0), samplePtr, patternPtr, uint16(1), [8]byte{}, table, sample.Header, uint16(len(pattern)), uint16(2), uint32(0), pattern, sample.Data} {
			if err := binary.Write(&raw, binary.LittleEndian, part); err != nil {
				t.Fatal(err)
			}
		}

		data, err := readIT(&raw, nil)
		if err != nil {
			t.Fatal(err)
		}

		var user settings.UserSettings
		user.Reset()
		player, err := machine.NewMachine(data, user)
		if err != nil {
			t.Fatal(err)
		}

		out := sampler.NewSampler(48000, 2, 1, nil)
		out.Stereo = &mixing.StereoMixer{}
		for range 2 {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}
		}

		return out.Stereo.Frames
	}

	dry := render(0, 0, nil, 0, 0x7f)
	cutoff := render(0, 0, nil, 0, 0x20)
	resonance := render(0, 0, nil, 0, 0x88)
	if slices.Equal(dry, cutoff) || slices.Equal(dry, resonance) || slices.Equal(cutoff, resonance) {
		t.Fatal("default filter macros did not produce distinct audio")
	}

	table := make([]byte, 4896)
	copy(table[(9+3)*32:], "F0F001z")
	copy(table[(9+16)*32:], "F0F00020")
	if !slices.Equal(render(itfile.IMPMFlagReqEmbedMidi, 0, table, 3, 0x40), resonance) ||
		!slices.Equal(render(0, itfile.IMPMSpecialFlagEmbedMidi, table, 3, 0x80), cutoff) ||
		!slices.Equal(render(0, itfile.IMPMSpecialFlagEmbedMidi, table, 0, 0x20), dry) ||
		!slices.Equal(render(0, itfile.IMPMSpecialFlagEmbedMidi, nil, 0, 0x20), cutoff) {
		t.Fatal("embedded table, blank override or missing-table fallback disagrees with reference PCM")
	}
}

func TestITDuplicateChecks(t *testing.T) {
	for _, test := range []struct {
		name       string
		check      itfile.DuplicateCheckType
		key, inst  byte
		legacy     bool
		wantVoices int
	}{
		{"disabled", 0, 60, 1, false, 4},
		{"earlier-key", 1, 60, 1, false, 3},
		{"foreground-key", 1, 62, 1, false, 3},
		{"same-remap", 1, 61, 1, false, 4},
		{"shared-sample", 2, 61, 1, false, 3},
		{"other-instrument", 2, 60, 2, false, 4},
		{"all-samples", 3, 61, 1, false, 2},
		{"implicit-instrument", 1, 60, 0, false, 3},
		{"legacy", 0, 60, 1, true, 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			var file itfile.File
			file.Head.Flags, file.Head.ChannelVol[1] = itfile.IMPMFlagUseInstruments, 64
			file.Samples = []itfile.FullSample{itConstantSample(64), itConstantSample(48)}
			header := &itfile.IMPIInstrument{GlobalVolume: 128, NewNoteAction: itfile.NewNoteActionContinue, DuplicateCheckType: test.check}
			header.NoteSampleKeyboard[60] = itfile.NoteSample{Note: 60, Sample: 1}
			header.NoteSampleKeyboard[61] = header.NoteSampleKeyboard[60]
			header.NoteSampleKeyboard[62] = itfile.NoteSample{Note: 62, Sample: 2}
			file.Instruments = []itfile.IMPIIntf{header, header}
			if test.legacy {
				file.Instruments[0] = &itfile.IMPIInstrumentOld{NewNoteAction: itfile.NewNoteActionContinue, DuplicateNoteCheck: itfile.DuplicateNoteCheckOn, NoteSampleKeyboard: header.NoteSampleKeyboard}
			}

			pattern := []byte{0x81, 3, 60, 1, 0x82, 3, 60, 1, 0, 0x81, 3, 62, 1, 0}
			if test.inst == 0 {
				pattern = append(pattern, 0x81, 1, test.key, 0)
			} else {
				pattern = append(pattern, 0x81, 3, test.key, test.inst, 0)
			}

			player := itPitchPlayer(t, &file, 3, pattern)
			for range 7 {
				if err := player.Advance(); err != nil {
					t.Fatal(err)
				}
			}

			pool := player.(machine.VoiceController)
			active := 0
			for slot := range pool.VoiceSlots() {
				if _, ok := pool.VoiceAt(slot); ok {
					active++
				}
			}

			if active != test.wantVoices {
				t.Fatalf("got %d voices, want %d",
					active,
					test.wantVoices)
			}
		})
	}
}

func TestITDuplicateActions(t *testing.T) {
	render := func(action itfile.DuplicateCheckAction, explicit bool) []mixing.StereoFrame {
		t.Helper()
		var file itfile.File
		file.Head.Flags = itfile.IMPMFlagUseInstruments
		file.Samples = []itfile.FullSample{itConstantSample(64)}
		header := &itfile.IMPIInstrument{GlobalVolume: 128, Fadeout: 128, NewNoteAction: itfile.NewNoteActionContinue,
			DuplicateCheckType: itfile.DuplicateCheckTypeNote, DuplicateCheckAction: action}
		header.NoteSampleKeyboard[60] = itfile.NoteSample{Note: 60, Sample: 1}
		env := &header.VolumeEnvelope
		env.Flags, env.Count = itfile.EnvelopeFlagEnvelopeOn|itfile.EnvelopeFlagSustainLoopOn, 2
		env.NodePoints[0].Y, env.NodePoints[1].Tick = 64, 4
		other := &itfile.IMPIInstrument{NoteSampleKeyboard: header.NoteSampleKeyboard, NewNoteAction: itfile.NewNoteActionCut}
		file.Instruments = []itfile.IMPIIntf{header, other}
		pattern := []byte{0x81, 3, 60, 1, 0, 0x81, 3, 60, 2, 0}
		if explicit {
			header.DuplicateCheckType = itfile.DuplicateCheckTypeOff
			pattern = append(pattern, 0x81, 15, 60, 1, 0, 'S'-'@', 0x70+byte(action), 0)
		} else {
			pattern = append(pattern, 0x81, 7, 60, 1, 0, 0)
		}

		player := itPitchPlayer(t, &file, 3, pattern)
		out := sampler.NewSampler(48000, 2, 1, nil)
		out.Stereo = &mixing.StereoMixer{}
		for range 9 {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}
		}

		return out.Stereo.Frames
	}

	var levels []volume.Volume
	for _, action := range []itfile.DuplicateCheckAction{itfile.DuplicateCheckActionCut, itfile.DuplicateCheckActionOff, itfile.DuplicateCheckActionFade} {
		got, want := render(action, false), render(action, true)
		if !slices.Equal(got, want) {
			t.Fatalf("duplicate action %d differs from explicit past-note command",
				action)
		}

		levels = append(levels, got[len(got)-1][0])
	}

	if levels[0] != 0 || levels[1] <= 0 || levels[2] <= levels[1] {
		t.Fatalf("expected distinct cut, release and fade levels, got %v",
			levels)
	}
}

func TestITEnvelopeCarry(t *testing.T) {
	for _, test := range []struct {
		carry  bool
		writer uint16
	}{{false, 0}, {true, 0}, {true, 0x5116}} {
		carry := test.carry
		var file itfile.File
		file.Head.TrackerVersion = test.writer
		file.Head.Flags = itfile.IMPMFlagUseInstruments
		file.Samples = []itfile.FullSample{itConstantSample(64), itConstantSample(64)}
		header := &itfile.IMPIInstrument{GlobalVolume: 128}
		header.NoteSampleKeyboard[60] = itfile.NoteSample{Note: 60, Sample: 1}
		header.NoteSampleKeyboard[61] = itfile.NoteSample{Note: 60, Sample: 2}
		env := &header.VolumeEnvelope
		env.Flags, env.Count = itfile.EnvelopeFlagEnvelopeOn, 2
		if carry {
			env.Flags |= 8
		}

		env.NodePoints[0].Y, env.NodePoints[1].Tick = 64, 16
		file.Instruments = []itfile.IMPIIntf{header, header}
		player := itPitchPlayerWithNNA(t, &file, 5, []byte{
			0x81, 3, 60, 1, 0,
			0x81, 3, 60, 1, 0,
			0x81, 1, 255, 0,
			0x81, 3, 61, 1, 0,
			0x81, 3, 61, 2, 0,
		}, false)
		const framesPerTick = 1024
		out := sampler.NewSampler(50*framesPerTick, 2, 1, nil)
		out.Stereo = &mixing.StereoMixer{}
		var initial volume.Volume
		for tick := range 15 {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			frames := out.Stereo.Frames
			got := frames[len(frames)-1][0]
			if tick == 0 {
				initial = got
			} else if tick == 1 && !(frames[0][0] > frames[800][0] && frames[800][0] > got) {
				t.Fatal("envelope did not ramp across the tick")
			}

			pos := tick
			if tick >= 12 {
				pos -= 12
			} else if (!carry || test.writer == 0x5116) && tick >= 9 {
				pos -= 9
			} else if !carry && tick >= 3 {
				pos -= 3
			}

			if want := initial * volume.Volume(16-pos) / 16; initial == 0 || math.Abs(float64(got-want)) > 1e-6 {
				t.Fatalf("carry %t tick %d: got %g, want %g",
					carry,
					tick,
					got,
					want)
			}
		}
	}
}

func TestITModPlugVariation(t *testing.T) {
	header := itfile.IMPIInstrument{RandomVolumeVariation: 32, RandomPanVariation: 13}
	header.NoteSampleKeyboard[60] = itfile.NoteSample{Note: 60, Sample: 1}
	header.PanningEnvelope.Count = 2
	header.PanningEnvelope.NodePoints[1].Tick = 10
	for _, test := range []struct {
		upgrade, enabled bool
		vol, pan         uint8
	}{
		{true, false, 50, 4},
		{false, false, 32, 4},
		{false, true, 32, 0},
	} {
		if test.enabled {
			header.PanningEnvelope.Flags = itfile.EnvelopeFlagEnvelopeOn
		}

		config := convertITInstrumentSettings{version: 0x01160000, foundSwing: !test.upgrade}
		converted, err := convertITInstrumentToInstrument(&header, itPeriod.LinearConverter, []itfile.FullSample{itConstantSample(64)}, config, nil, nil)
		if err != nil {
			t.Fatal(err)
		}

		values := converted[0].Inst.Static
		if !values.LegacySwing || values.VolumeVariation != test.vol || values.PanVariation != test.pan {
			t.Fatalf("%+v: volume %d pan %d",
				test,
				values.VolumeVariation,
				values.PanVariation)
		}
	}
}

func TestITVariationLimits(t *testing.T) {
	for _, amounts := range [][2]byte{{}, {73, 13}, {255, 255}} {
		header := itfile.IMPIInstrument{RandomVolumeVariation: itfile.Percentage8(amounts[0]), RandomPanVariation: itfile.Percentage8(amounts[1])}
		header.NoteSampleKeyboard[60] = itfile.NoteSample{Note: 60, Sample: 1}
		converted, err := convertITInstrumentToInstrument(&header, itPeriod.LinearConverter, []itfile.FullSample{itConstantSample(64)}, convertITInstrumentSettings{}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}

		values := converted[0].Inst.Static
		if values.VolumeVariation != min(amounts[0], 100) || values.PanVariation != min(amounts[1], 64) {
			t.Fatalf("input %v: volume %d pan %d",
				amounts,
				values.VolumeVariation,
				values.PanVariation)
		}
	}
}

func TestITRenderedPitch(t *testing.T) {
	const transition = 400
	const outputRate = 48000
	for _, test := range []struct {
		name   string
		writer uint16
		flags  itfile.IMPMFlags
		key    itfile.Note
		hz     float64
	}{
		{"reference", 0x0214, itfile.IMPMFlagUseInstruments, 60, 22050},
		{"remapped", 0x0214, itfile.IMPMFlagUseInstruments, 69, 37083},
		{"high", 0x5131, itfile.IMPMFlagUseInstruments, 81, 74167},
		{"legacy", 0x5129, itfile.IMPMFlagUseInstruments, 69, 37188.1875},
		{"linear", 0x0214, itfile.IMPMFlagUseInstruments | itfile.IMPMFlagLinearSlides, 60, 22050},
		{"sample", 0x0214, 0, 60, 22050},
	} {
		t.Run(test.name, func(t *testing.T) {
			var file itfile.File
			file.Head.TrackerVersion, file.Head.Flags = test.writer, test.flags
			if test.flags.IsUseInstruments() {
				header := &itfile.IMPIInstrument{GlobalVolume: 128}
				header.NoteSampleKeyboard[60] = itfile.NoteSample{Note: test.key, Sample: 1}
				file.Instruments = []itfile.IMPIIntf{header}
			}

			raw := make([]byte, 2048)
			for pos := transition; pos < len(raw); pos++ {
				raw[pos] = 96
			}

			file.Samples = []itfile.FullSample{{Header: itfile.Sample{Flags: itfile.SampleFlagSampleExists, Length: uint32(len(raw)), ConvertFlags: 1, GlobalVolume: 64, Volume: 64, C5Speed: 22050}, Data: raw}}
			player := itPitchPlayer(t, &file, 1, []byte{0x81, 3, 60, 1, 0})
			out := sampler.NewSampler(outputRate, 2, 0.5, nil)
			out.Stereo = &mixing.StereoMixer{}
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			frames := out.Stereo.Frames
			first := slices.IndexFunc(frames, func(frame mixing.StereoFrame) bool { return frame[0] > frames[len(frames)-1][0]/2 })
			if want := int(math.Ceil((transition - 0.5) * outputRate / test.hz)); first != want {
				t.Fatalf("step at frame %d, want %d (%g Hz)",
					first,
					want,
					test.hz)
			}
		})
	}
}

func TestITAmigaSlides(t *testing.T) {
	var file itfile.File
	file.Head.TrackerVersion, file.Head.Flags = 0x0214, itfile.IMPMFlagUseInstruments
	header := &itfile.IMPIInstrument{GlobalVolume: 128}
	header.NoteSampleKeyboard[69] = itfile.NoteSample{Note: 69, Sample: 1}
	header.NoteSampleKeyboard[72] = itfile.NoteSample{Note: 72, Sample: 1}
	file.Instruments = []itfile.IMPIIntf{header}
	file.Samples = []itfile.FullSample{{Header: itfile.Sample{Flags: itfile.SampleFlagSampleExists, Length: 16384, GlobalVolume: 64, Volume: 64, C5Speed: 22050}, Data: make([]byte, 16384)}}
	player := itPitchPlayer(t, &file, 3, []byte{
		0x81, 11, 69, 1, 'F' - '@', 1, 0,
		0x81, 9, 72, 'G' - '@', 4, 0,
		0x81, 8, 'G' - '@', 0, 0,
	})
	channel := player.(interface {
		GetChannelPeriod(index.Channel) (period.Hertz, error)
	})
	for tick, want := range []period.Hertz{37083, 37471, 37867, 37867, 39540, 41367, 41367, 43372, 44100} {
		if err := player.Advance(); err != nil {
			t.Fatal(err)
		}

		if got, err := channel.GetChannelPeriod(0); err != nil || got != want {
			t.Fatalf("tick %d: got %d Hz, want %d (%v)",
				tick,
				got,
				want,
				err)
		}
	}
}

func TestITAmigaSampleChanges(t *testing.T) {
	for _, test := range []struct {
		flags itfile.IMPMFlags
		want  period.Hertz
	}{
		{0, 37083},
		{0x20, 18541},
	} {
		var file itfile.File
		file.Head.TrackerVersion, file.Head.Flags = 0x0214, test.flags
		for _, rate := range []uint32{22050, 11025} {
			file.Samples = append(file.Samples, itfile.FullSample{
				Header: itfile.Sample{Flags: itfile.SampleFlagSampleExists, Length: 16384, GlobalVolume: 64, Volume: 64, C5Speed: rate},
				Data:   make([]byte, 16384),
			})
		}
		player := itPitchPlayer(t, &file, 3, []byte{
			0x81, 3, 60, 1, 0,
			0x81, 2, 2, 0,
			0x81, 11, 69, 1, 'G' - '@', 0x80, 0,
		})
		channel := player.(interface {
			GetChannelPeriod(index.Channel) (period.Hertz, error)
		})
		for row, want := range []period.Hertz{22050, 11025, test.want} {
			for range 3 {
				if err := player.Advance(); err != nil {
					t.Fatal(err)
				}
			}

			if got, err := channel.GetChannelPeriod(0); err != nil || got != want {
				t.Fatalf("flags %02x row %d: got %d Hz, want %d (%v)",
					test.flags,
					row,
					got,
					want,
					err)
			}
		}
	}
}

func TestSchismPortaDates(t *testing.T) {
	if got := common.SchismDate(0x1051, 0); got != 20091101 {
		t.Fatal(got)
	}

	for _, date := range []int{20220429, 20220430, 20231021, 20231022, 20241012, 20241013} {
		epoch := time.Date(2009, 10, 31, 0, 0, 0, 0, time.UTC)
		stamp := time.Date(date/10000, time.Month(date/100%100), date%100, 0, 0, 0, 0, time.UTC)
		days := uint32(stamp.Sub(epoch) / (24 * time.Hour))
		if got := common.SchismDate(0x1fff, days); got != date {
			t.Fatalf("%d got %d",
				date,
				got)
		}
	}
}

func TestITAutoVibratoHeader(t *testing.T) {
	for index, want := range []uint8{0, 1, 2, 3, 8, 0, 0, 0} {
		var sample itfile.FullSample
		sample.Header.Length = 1
		sample.Header.VibratoSpeed, sample.Header.VibratoDepth = 9, 0x87
		sample.Header.VibratoSweep, sample.Header.VibratoType = 53, 0xf8|uint8(index)
		var inst instrument.Instrument[period.Amiga, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]
		inst.Static.PC = itPeriod.AmigaConverter
		var payload instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning]
		if err := addSampleInfoToConvertedInstrument(&inst, &payload, &sample, 1, convertITInstrumentSettings{}, nil); err != nil {
			t.Fatal(err)
		}

		if got := inst.Static.AutoVibrato; got.PC == nil || !got.Enabled || got.Depth != 7 || got.Rate != 9 || got.Sweep != 53 || got.WaveformSelection != want {
			t.Fatalf("index %d: %+v want selector %d",
				index,
				got,
				want)
		}
	}
}

func TestITLegacyEnvelope(t *testing.T) {
	old := itfile.IMPIInstrumentOld{
		Flags:            itfile.IMPIOldFlagUseVolumeLoop | itfile.IMPIOldFlagUseSustainVolumeLoop,
		VolumeLoopStart:  1,
		VolumeLoopEnd:    2,
		SustainLoopStart: 1,
		SustainLoopEnd:   1,
		Fadeout:          32,
	}

	old.NoteSampleKeyboard[60] = itfile.NoteSample{Note: 60, Sample: 1}
	old.NodePoints = [25]itfile.NodePoint16{
		{Tick: 0, Magnitude: 80},
		{Tick: 7, Magnitude: 32},
		{Tick: 19, Magnitude: 12},
		{Tick: 255},
		{Tick: 30, Magnitude: 56},
	}

	samples := []itfile.FullSample{
		{
			Header: itfile.Sample{
				Length:       1,
				GlobalVolume: 64,
			},
			Data: []byte{1},
		},
	}

	for _, enabled := range []bool{false, true} {
		if enabled {
			old.Flags |= itfile.IMPIOldFlagUseVolumeEnvelope
		}

		converted, err := convertITInstrumentOldToInstrument(&old, itPeriod.LinearConverter, samples, convertITInstrumentSettings{}, nil)
		if err != nil {
			t.Fatal(err)
		}

		payload := converted[0].Inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
		env := payload.VolEnv
		if payload.FadeOut.Amount != 1.0/16 || env.Enabled != enabled || len(env.Values) != 3 || env.Length != 19 || env.Values[0].Y != 64 || env.Values[1].Length != 12 || env.Values[2].Y != 12 {
			t.Fatalf("legacy envelope: %+v",
				env)
		}

		if pos, _ := env.Loop.CalcPos(20, 19); pos != 7 {
			t.Fatalf("legacy loop at %d",
				pos)
		}
		if pos, _ := env.Sustain.CalcPos(14, 19); pos != 7 {
			t.Fatalf("legacy sustain at %d",
				pos)
		}
	}

	modern := itfile.IMPIInstrument{Fadeout: 32, NoteSampleKeyboard: old.NoteSampleKeyboard, GlobalVolume: 128}
	converted, err := convertITInstrumentToInstrument(&modern, itPeriod.LinearConverter, samples, convertITInstrumentSettings{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	if converted[0].Inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning]).FadeOut.Amount != 1.0/32 {
		t.Fatal("modern fade scale")
	}
}

func TestITMalformedEnvelope(t *testing.T) {
	input := itfile.Envelope{Flags: itfile.EnvelopeFlagEnvelopeOn | itfile.EnvelopeFlagLoopOn, Count: 255, LoopEnd: 32}
	input.NodePoints[0] = itfile.NodePoint24{Tick: 12, Y: -5}
	input.NodePoints[1] = itfile.NodePoint24{Tick: 300, Y: 110}
	input.NodePoints[2].Tick = 20
	var env envelope.Envelope[itVolume.Volume]
	if err := convertEnvelope(&env, &input, convertVolEnvValue); err != nil {
		t.Fatal(err)
	}

	if len(env.Values) != 25 || env.Values[0].Pos != 0 || env.Values[0].Y != 0 || env.Values[1].Y != 64 || env.Values[2].Pos != 532 || env.Values[1].Length != 232 || env.Loop.Enabled() {
		t.Fatalf("malformed envelope: %+v",
			env)
	}

	input.Count = 0
	if err := convertEnvelope(&env, &input, convertVolEnvValue); err != nil || env.Enabled || env.Length != 0 || env.Loop.Enabled() {
		t.Fatalf("empty envelope %+v %v",
			env,
			err)
	}
}

func TestITEnvelopeNodeTicks(t *testing.T) {
	input := itfile.Envelope{Flags: itfile.EnvelopeFlagEnvelopeOn | itfile.EnvelopeFlagLoopOn | itfile.EnvelopeFlagSustainLoopOn, Count: 3, LoopBegin: 1, LoopEnd: 2, SustainLoopBegin: 1, SustainLoopEnd: 1}
	input.NodePoints[1].Tick, input.NodePoints[2].Tick = 8, 20
	var env envelope.Envelope[itVolume.Volume]
	if err := convertEnvelope(&env, &input, convertVolEnvValue); err != nil {
		t.Fatal(err)
	}

	for tick, want := range map[int]int{0: 0, 8: 8, 20: 20, 21: 8, 22: 9} {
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
}

func TestITEmptyOrderDuration(t *testing.T) {
	file := itfile.File{
		Head: itfile.ModuleHeader{
			OrderCount:           2,
			PatternCount:         2,
			InitialSpeed:         2,
			InitialTempo:         125,
			GlobalVolume:         128,
			MixingVolume:         64,
			TrackerCompatVersion: 0x215,
		},
		OrderList: []uint8{0, 1},
		Patterns: []itfile.PackedPattern{
			{Length: 64, Rows: 64, Data: make([]byte, 64)},
			{Length: 1, Rows: 1, Data: []byte{0}},
		},
	}

	data, err := convertItFileToTypedSong[period.Amiga](&file, nil, false, nil)
	if err != nil {
		t.Fatal(err)
	}

	var user settings.UserSettings
	user.Reset()
	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	clock := player.(interface{ GetPosition() machine.Position })
	for tick := range 129 {
		if err := player.Advance(); err != nil {
			t.Fatal(err)
		}

		pos := clock.GetPosition()
		if int(pos.Order) != tick/128 || int(pos.Row) != tick/2%64 || pos.Tick != tick%2 {
			t.Fatalf("tick %d: position %+v",
				tick,
				pos)
		}
	}
}

func TestITPitchPanAndDisabledEnvelope(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		header := itfile.IMPIInstrument{
			PitchPanSeparation: 16,
			PitchPanCenter:     60,
			GlobalVolume:       128,
		}

		header.NoteSampleKeyboard[60] = itfile.NoteSample{Note: 60, Sample: 1}
		header.PanningEnvelope.Count = 1
		if enabled {
			header.PanningEnvelope.Flags = itfile.EnvelopeFlagEnvelopeOn
		}

		header.VolumeEnvelope.Count = 1
		header.VolumeEnvelope.NodePoints[0].Y = 32
		samples := []itfile.FullSample{{Header: itfile.Sample{Length: 1, GlobalVolume: 64}, Data: []byte{1}}}
		converted, err := convertITInstrumentToInstrument(&header, itPeriod.LinearConverter, samples, convertITInstrumentSettings{}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}

		current := itVoice.New(voice.VoiceConfig[period.Linear, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{
			PC:            itPeriod.LinearConverter,
			InitialVolume: 64,
			InitialMixing: 128,
			PanEnabled:    true,
			InitialPan:    96,
		})
		if err := current.Setup(converted[0].Inst); err != nil {
			t.Fatal(err)
		}

		current.Attack()
		output := current.(voice.RenderSampler[period.Linear])
		for key, pan := range map[note.Semitone]itPanning.Panning{48: 0, 59: 88, 60: 96, 61: 104, 80: 256} {
			if err := current.(voice.PitchPanModulator[itPanning.Panning]).SetPitchPanNote(key); err != nil {
				t.Fatal(err)
			}

			if got := output.GetFinalPan(); got != pan.ToPosition() {
				t.Fatalf("pan envelope %v, key %d: got %v want %v",
					enabled,
					key,
					got,
					pan.ToPosition())
			}
		}

		if output.GetFinalVolume() != 1 {
			t.Fatal("disabled volume envelope affected the note")
		}

		if err := current.(interface{ EnableVolumeEnvelope(bool) error }).EnableVolumeEnvelope(true); err != nil || output.GetFinalVolume() != .5 {
			t.Fatalf("enabling stored node: gain %v, err=%v",
				output.GetFinalVolume(),
				err)
		}
	}
}

func TestITKeyboardSlots(t *testing.T) {
	var file itfile.File
	file.Head.Flags = itfile.IMPMFlagUseInstruments
	header := &itfile.IMPIInstrument{}
	header.NoteSampleKeyboard[0] = itfile.NoteSample{Note: 0, Sample: 1}
	header.NoteSampleKeyboard[60] = itfile.NoteSample{Note: 60, Sample: 1}
	header.NoteSampleKeyboard[62] = itfile.NoteSample{Note: 62, Sample: 2}
	file.Instruments = []itfile.IMPIIntf{header, &itfile.IMPIInstrument{}}
	file.Samples = []itfile.FullSample{{}}
	data, err := convertItFileToTypedSong[period.Amiga](&file, nil, false, nil)
	if err != nil {
		t.Fatal(err)
	}

	for _, key := range []note.Semitone{0, 60, 61, 62, 120} {
		inst, pitch := data.GetInstrument(1, key)
		if (inst != nil) != (key == 0 || key == 60) || pitch != key || !data.IsUnmappedKey(2, key) {
			t.Fatalf("key %d: instrument %v, pitch %d",
				key,
				inst,
				pitch)
		}
	}
}

func TestITCompatiblePortaMemory(t *testing.T) {
	for _, flags := range []itfile.IMPMFlags{0, 0x20} {
		var file itfile.File
		file.Head.Flags = flags
		data, err := convertItFileToTypedSong[period.Amiga](&file, nil, false, nil)
		if err != nil {
			t.Fatal(err)
		}

		mem := &data.ChannelSettings[0].Memory
		mem.PortaDown(4)
		if mem.PortaUp(0) != 4 || (mem.PortaToNote(0) == 4) != (flags == 0) {
			t.Fatalf("E04 F00 G00 memory mismatch for flags %02X",
				flags)
		}

		mem.PortaToNote(7)
		if (mem.PortaDown(0) == 7) != (flags == 0) {
			t.Fatalf("G07 E00 memory mismatch for flags %02X",
				flags)
		}
	}
}

func TestITSampleGainAndRate(t *testing.T) {
	for _, test := range []struct {
		sample  itfile.Volume
		inst    itfile.FineVolume
		channel itVolume.FineVolume
		want    volume.Volume
	}{
		{0, 128, 128, 0},
		{64, 0, 128, 0},
		{32, 64, 128, 0.25},
		{32, 64, 64, 0.125},
		{64, 128, 128, 1},
	} {
		var mono sampling.Pos
		for _, flags := range []itfile.SampleFlags{0, itfile.SampleFlagStereo} {
			header := itfile.IMPIInstrument{GlobalVolume: test.inst}
			header.NoteSampleKeyboard[60] = itfile.NoteSample{Note: 60, Sample: 1}
			samples := []itfile.FullSample{
				{
					Header: itfile.Sample{
						Length:       256,
						Flags:        flags,
						GlobalVolume: test.sample,
						Volume:       64,
						C5Speed:      11025,
					},
				},
			}

			converted, err := convertITInstrumentToInstrument(&header, itPeriod.LinearConverter, samples, convertITInstrumentSettings{}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}

			inst := converted[0].Inst
			current := itVoice.New(voice.VoiceConfig[period.Linear, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]{
				PC:            itPeriod.LinearConverter,
				InitialVolume: 64,
				InitialMixing: test.channel,
			})
			if err := current.Setup(inst); err != nil {
				t.Fatal(err)
			}

			if err := current.(voice.FreqModulator[period.Linear]).SetPeriod(itPeriod.LinearConverter.GetPeriod(note.Normal(60))); err != nil {
				t.Fatal(err)
			}

			current.Attack()
			source := current.(voice.RenderSampler[period.Linear])
			if source.GetFinalVolume() != test.want || source.GetSampleRate() != 11025 {
				t.Fatalf("%+v flags=%d: gain %v rate %v",
					test,
					flags,
					source.GetFinalVolume(),
					source.GetSampleRate())
			}

			if err := voice.AdvanceAndTick(current, itPeriod.LinearConverter, mixer.Details{SampleRate: 48000, Samples: 127}); err != nil {
				t.Fatal(err)
			}

			pos, err := source.GetPos()
			if err != nil || pos.Pos == 0 || flags != 0 && pos != mono {
				t.Fatalf("mono=%v flags=%d cursor=%v err=%v",
					mono,
					flags,
					pos,
					err)
			}

			mono = pos
		}
	}
}

func TestITEchoSlotMetadata(t *testing.T) {
	for _, size := range []uint32{16, 17} {
		header := itfile.ModuleHeader{IMPM: [4]byte{'I', 'M', 'P', 'M'}, TrackerVersion: 0x5131, SpecialFlags: 2}
		var raw bytes.Buffer
		for _, part := range []any{header, uint16(0), []byte("FX04"), uint32(176), []byte("OMXD"), uint32(0xef3e932c), [4]byte{2, 3, 18, 0}, uint32(0x86), [112]byte{}, uint32(24), [6]float32{0, 0.3, 0.6, 0.25, 0.75, 1}, size, []byte("PROG"), uint32(0), []byte("DWRT"), float32(0.375)} {
			if err := binary.Write(&raw, binary.LittleEndian, part); err != nil {
				t.Fatal(err)
			}
		}

		data, err := readIT(&raw, nil)
		if err != nil {
			t.Fatal(err)
		}

		plugins, _ := data.(interface {
			GetFilterPlugins() (map[int]filter.Info, []uint32)
		}).GetFilterPlugins()
		want := filter.SlotMix{Flags: 2, Mode: 3, Gain: 18, Output: 0x86}
		if size == 16 {
			want.DryRatio = 0.375
		}

		if plugins[4].Slot != want {
			t.Fatalf("size %d: got %+v want %+v",
				size,
				plugins[4].Slot,
				want)
		}
	}
}

func TestITEchoSavedVersion(t *testing.T) {
	if _, ok := any(&itfile.File{}).(interface{ LastSavedVersion() uint32 }); !ok {
		t.Skip("reader does not expose the OpenMPT saved version")
	}

	for _, version := range []uint32{0, 0x0126ffff, 0x01270000, 0x013005ff, 0x01300600} {
		header := itfile.ModuleHeader{IMPM: [4]byte{'I', 'M', 'P', 'M'}, TrackerVersion: 0x5130}
		copy(header.Reserved3C[:], "OMPT")
		var raw bytes.Buffer
		for _, part := range []any{header, []byte("FX04"), uint32(156), []byte("OMXD"), uint32(0xef3e932c), [120]byte{}, uint32(24), [6]float32{0, 0.3, 0.6, 0.25, 0.75, 1}, []byte("STPMVWSL"), uint16(4), version} {
			if err := binary.Write(&raw, binary.LittleEndian, part); err != nil {
				t.Fatal(err)
			}
		}

		file, err := itfile.Read(&raw)
		if err != nil {
			t.Fatal(err)
		}

		data, err := convertItFileToTypedSong[period.Linear](file, nil, true, nil)
		if err != nil {
			t.Fatal(err)
		}

		want := float32(0.25)
		if version == 0 || version >= 0x01270000 && version < 0x01300600 {
			want = 499.0 / 1999
		}

		if effect, ok := data.FilterPlugins[4].Params.(filter.EchoFilterSettings); !ok || effect.LeftDelay != want {
			t.Fatalf("version %08x: Echo %+v, want left delay %v",
				version,
				effect,
				want)
		}
	}
}

func TestITSamplePreAmp(t *testing.T) {
	for _, test := range []struct {
		writer   uint16
		channels int
		preamp   itfile.FineVolume
		want     volume.Volume
	}{
		{0x0217, 1, 100, 266.0 / 2048},
		{0x0217, 6, 100, 228.0 / 2048},
		{0x0217, 14, 100, 168.0 / 2048},
		{0x0217, 15, 100, 168.0 / 2048},
		{0x0217, 16, 100, 160.0 / 2048},
		{0x0217, 64, 100, 136.0 / 2048},
		{0x0217, 14, 0, 0},
		{0x0217, 14, 1, 1.0 / 2048},
		{0x0214, 14, 100, 100.0 / 512},
		{0x5130, 14, 255, 0.25},
	} {
		var file itfile.File
		file.Head.TrackerVersion, file.Head.TrackerCompatVersion = test.writer, 0x0200
		file.Head.Flags = itfile.IMPMFlagStereo | itfile.IMPMFlagLinearSlides
		file.Head.OrderCount, file.Head.PatternCount, file.Head.SampleCount = 1, 1, 1
		file.Head.InitialSpeed, file.Head.InitialTempo = 6, 125
		file.Head.GlobalVolume, file.Head.MixingVolume = 128, test.preamp
		file.Head.ChannelVol[0], file.Head.ChannelPan[0] = 64, 32
		file.OrderList = []uint8{0}
		file.Samples = []itfile.FullSample{itConstantSample(64)}
		pattern := []byte{0x81, 3, 60, 1}
		if test.channels > 1 {
			pattern = append(pattern, 0x80|byte(test.channels), 8, 1, 6)
		}

		pattern = append(pattern, 0, 0)
		file.Patterns = []itfile.PackedPattern{{Length: uint16(len(pattern)), Rows: 2, Data: pattern}}
		data, err := convertItFileToSong(&file, nil, nil)
		if err != nil {
			t.Fatal(err)
		}

		player, err := machine.NewMachine(data, settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		direct := sampler.NewSampler(44100, 2, 1, nil)
		direct.Stereo = &mixing.StereoMixer{}
		check := func(want volume.Volume) {
			t.Helper()
			if err := player.Tick(direct); err != nil {
				t.Fatal(err)
			}

			if pair := direct.Stereo.Frames[100]; pair != (mixing.StereoFrame{want, want}) {
				t.Fatalf("%+v: direct %v, want %v per side",
					test,
					pair,
					want)
			}
		}
		check(test.want)

		controls := player.(interface {
			SetGlobalVolume(itVolume.FineVolume) error
			SetMixingVolume(volume.Volume) error
		})
		if err := controls.SetGlobalVolume(64); err != nil {
			t.Fatal(err)
		}

		if err := controls.SetMixingVolume(0.5); err != nil {
			t.Fatal(err)
		}

		var gain volume.Volume
		var raw mixing.MixBuffer
		const framesPerTick = 1024
		premix := sampler.NewSampler(50*framesPerTick, 2, 1, func(block *output.PremixData) {
			gain = block.MixerVolume
			raw.Flatten(block.SamplesLen, block.Data)
		})
		premix.ReusePremix = true
		if err := player.Tick(premix); err != nil {
			t.Fatal(err)
		}

		wantGain := volume.Volume(0.25)
		if test.writer == 0x0217 {
			wantGain = 0.5
			if test.preamp == 100 && raw[100].Get(0) <= raw[framesPerTick-1].Get(0) {
				t.Fatal("legacy global volume change did not ramp the sample gain")
			}
		} else if raw[100] != raw[framesPerTick-1] {
			t.Fatal("master volume change ramped the sample gain")
		}

		pair := raw[framesPerTick-1].Apply(gain)
		if gain != wantGain || pair.StaticMatrix[0] != test.want/4 || pair.StaticMatrix[1] != test.want/4 {
			t.Fatalf("%+v: premix %v master %v, want %v per side and master %v",
				test,
				pair,
				gain,
				test.want/4,
				wantGain)
		}

		check(test.want / 4)
	}
}

func TestITMixProperties(t *testing.T) {
	for _, test := range []struct {
		mode   uint32
		preamp uint32
		gain   volume.Volume
		global bool
	}{
		{mixOriginal, 100, 168.0 / 512, true},
		{mixRC1, 192, 323.0 / 512, true},
		{mixRC2, 100, 168.0 / 512, false},
		{mixRC3, 100, 100.0 / 64, false},
		{mixCompatible, 0, 0, false},
		{mixCompatible, 192, 1.5, false},
		{mixCompatibleFT2, 100, 100.0 / 128, false},
		{mixCompatible, 3000, 2000.0 / 128, false},
	} {
		head := itfile.ModuleHeader{TrackerVersion: 0x5130, TrackerCompatVersion: 0x0214, MixingVolume: 64, Flags: itfile.IMPMFlagLinearSlides}
		copy(head.IMPM[:], "IMPM")
		copy(head.Reserved3C[:], "OMPT")
		var raw bytes.Buffer
		for _, part := range []any{head, []byte("STPM...C\x02\x00"), uint16(14), []byte(".MMP\x04\x00"), test.mode, []byte(".APS\x04\x00"), test.preamp} {
			if err := binary.Write(&raw, binary.LittleEndian, part); err != nil {
				t.Fatal(err)
			}
		}

		loaded, err := readIT(&raw, nil)
		if err != nil {
			t.Fatal(err)
		}

		mix := loaded.(*layout.Song[period.Hertz]).SampleMix
		if loaded.GetNumChannels() != 14 || mix == nil || mix.PreAmp != test.gain || mix.GlobalVolumeOnSamples != test.global || mix.LegacyGlobalRamp != (test.mode == mixRC2) {
			t.Fatalf("%+v: %d channels, mix %+v",
				test,
				loaded.GetNumChannels(),
				mix)
		}
	}
}

func TestITResamplingProperties(t *testing.T) {
	for _, count := range []uint16{0, 2} {
		var raw bytes.Buffer
		head := itfile.ModuleHeader{InstrumentCount: count, Flags: 8, TrackerVersion: 0x214, TrackerCompatVersion: 0x214}
		copy(head.IMPM[:], "IMPM")
		if count != 0 {
			head.Flags |= 4
		}

		write := func(value any) {
			t.Helper()
			if err := binary.Write(&raw, binary.LittleEndian, value); err != nil {
				t.Fatal(err)
			}
		}

		write(head)
		var inst itfile.IMPIInstrument
		copy(inst.IMPI[:], "IMPI")
		for key := range inst.NoteSampleKeyboard {
			inst.NoteSampleKeyboard[key].Note = itfile.Note(key)
		}

		for index := range int(count) {
			write(uint32(binary.Size(head) + 4*int(count) + index*binary.Size(inst)))
		}

		for range count {
			write(inst)
		}

		if count != 0 {
			raw.WriteString("XTPM...R\x04\x00")
			write([2]uint32{0, 4})
			raw.WriteString("..RV\x02\x00")
			write([2]uint16{101, 1001})
			raw.WriteString(".PiM\x01\x00\x01\x02")
		}

		raw.WriteString("STPMRSMP\x04\x00")
		write(uint32(3))
		positioned := bytes.NewReader(append([]byte("prefix"), raw.Bytes()...))
		if _, err := positioned.Seek(6, io.SeekStart); err != nil {
			t.Fatal(err)
		}

		for _, reader := range []io.Reader{&raw, positioned} {
			loaded, err := readIT(reader, nil)
			if err != nil {
				t.Fatal(err)
			}

			if got := loaded.(interface{ GetResampler() *sampling.Resampler }).GetResampler(); got.Mode() != sampling.SINC8LP {
				t.Fatalf("%d instruments: song mode %v",
					count,
					got)
			}

			for index := range int(count) {
				mapped, _ := loaded.GetInstrument(index+1, 60)
				converted := mapped.(*instrument.Instrument[period.Hertz, itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
				if converted.Static.VolumeRampUp != uint16(101+900*index) {
					t.Fatal("instrument attack override", index, converted.Static.VolumeRampUp)
				}

				if converted.Static.Resampler.Mode() != sampling.Mode(index*4) || converted.Static.PluginSlot != uint32(index+1) {
					t.Fatalf("instrument %d lost its resampling or plugin property",
						index+1)
				}
			}
		}

		if positioned.Len() != 0 {
			t.Fatalf("positioned reader: %d bytes remaining",
				positioned.Len())
		}
	}
}

func TestITPluginAssignments(t *testing.T) {
	for _, test := range []struct {
		modular, extended int
		want              uint32
	}{
		{-1, -1, 2},
		{120, -1, 120},
		{0, -1, 0},
		{120, 250, 250},
		{120, 0, 0},
		{120, 251, 0},
	} {
		var raw bytes.Buffer
		head := itfile.ModuleHeader{InstrumentCount: 1, Flags: 12, TrackerVersion: 0x214, TrackerCompatVersion: 0x214}
		copy(head.IMPM[:], "IMPM")
		inst := itfile.IMPIInstrument{MidiChannel: 130}
		copy(inst.IMPI[:], "IMPI")
		for key := range inst.NoteSampleKeyboard {
			inst.NoteSampleKeyboard[key].Note = itfile.Note(key)
		}

		for _, value := range []any{head, uint32(binary.Size(head) + 4), inst} {
			if err := binary.Write(&raw, binary.LittleEndian, value); err != nil {
				t.Fatal(err)
			}
		}

		if test.modular >= 0 {
			raw.WriteString("MSNI\x05\x00\x00\x00GULP")
			raw.WriteByte(byte(test.modular))
		}

		if test.extended >= 0 {
			raw.WriteString("XTPM..RV\x02\x00\x01\x00.PiM\x01\x00")
			raw.WriteByte(byte(test.extended))
		}

		data, err := readIT(&raw, nil)
		if err != nil {
			t.Fatal(err)
		}

		mapped, key := data.GetInstrument(1, 60)
		if test.want == 0 {
			if mapped != nil {
				t.Fatalf("%+v: assignment not cleared",
					test)
			}
			continue
		}

		converted, ok := mapped.(*instrument.Instrument[period.Hertz, itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
		if !ok || key != 60 || converted.Static.PluginSlot != test.want || converted.GetLength().Pos != 0 {
			t.Fatalf("%+v: mapped %v note %d",
				test,
				mapped,
				key)
		}
	}
}

func TestITUnavailableSlots(t *testing.T) {
	file := &itfile.File{Blocks: []itblock.Block{&itblock.ChannelFX{Slots: []uint32{1, 0, 250}}}}
	for _, id := range []string{"FX00", "FX02", "F249"} {
		fx := &itblock.FX{PluginType: itblock.PluginTypeVST, UniqueID: [4]byte{1, 2, 3, 4}, Data: []byte{11, 12, 13}, OutputRouting: 0x80 + 249}
		copy(fx.Identifier[:], id)
		if id == "F249" {
			fx.PluginType, fx.Data = itblock.PluginTypeDMO, make([]byte, 24)
			binary.LittleEndian.PutUint32(fx.UniqueID[:], 0xef3e932c)
		}

		file.Blocks = append(file.Blocks, fx)
	}

	data, err := convertItFileToTypedSong[period.Linear](file, nil, true, nil)
	if err != nil {
		t.Fatal(err)
	}

	file.Blocks[1].(*itblock.FX).Data[0] = 0
	if len(data.FilterPlugins) != 3 || data.FilterPlugins[249].Name != "echo" || data.FilterPlugins[2].Slot.Output != 0x80+249 || !bytes.Equal(data.FilterPlugins[0].Saved.Data, []byte{11, 12, 13}) {
		t.Fatalf("saved slots: %+v",
			data.FilterPlugins)
	}

	if len(data.ChannelPlugins) != 3 || data.ChannelPlugins[1] != 0 || data.ChannelPlugins[2] != 250 {
		t.Fatalf("CHFX: %v",
			data.ChannelPlugins)
	}
}

func TestITEchoIdentity(t *testing.T) {
	var raw bytes.Buffer
	if err := binary.Write(&raw, binary.LittleEndian, [6]float32{0, 0.3, 0.6, 0.25, 0.75, 1}); err != nil {
		t.Fatal(err)
	}

	fx := &itblock.FX{PluginType: itblock.PluginTypeDMO, Data: raw.Bytes(), DataLength: 24}
	copy(fx.Identifier[:], "FX04")
	copy(fx.LibraryName[:], "renamed")
	copy(fx.UserPluginName[:], "delay send")
	binary.LittleEndian.PutUint32(fx.UniqueID[:], 0xef3e932c)
	for _, test := range []struct {
		tracker, patch uint16
		legacy         bool
	}{
		{0x0215, 0, false},
		{0x5126, 0, false},
		{0x5127, 0, true},
		{0x5130, 0x05ff, true},
		{0x5130, 0x0600, false},
		{0x5131, 0, false},
	} {
		file := &itfile.File{Blocks: []itblock.Block{fx}}
		file.Head.TrackerVersion = test.tracker
		binary.LittleEndian.PutUint16(file.Head.Reserved3C[:], test.patch)
		data, err := convertItFileToTypedSong[period.Linear](file, nil, true, nil)
		if err != nil {
			t.Fatal(err)
		}

		want := filter.EchoFilterSettings{WetDryMix: 0.3, Feedback: 0.6, LeftDelay: 0.25, RightDelay: 0.75, PanDelay: 1}
		if test.legacy {
			want.LeftDelay, want.RightDelay = 499.0/1999, 1499.0/1999
		}

		if got := data.FilterPlugins[4]; got.Name != "echo" || got.Params != want {
			t.Fatalf("version %+v: got %+v, want %+v",
				test,
				got,
				want)
		}
	}

	copy(fx.UserPluginName[:], "Echo\x00")
	copy(fx.LibraryName[:], "Echo\x00")
	fx.PluginType = itblock.PluginTypeVST
	if _, err := common.DecodeFilter(fx, 0); err == nil {
		t.Fatal("VST mistaken for DMO")
	}

	fx.PluginType = itblock.PluginTypeDMO
	fx.UniqueID[0]++
	if _, err := common.DecodeFilter(fx, 0); err == nil {
		t.Fatal("unrelated DMO named Echo was accepted")
	}

	fx.UniqueID[0]--
	valid := fx.Data
	fx.Data = append(valid, 42)
	if info := common.PluginInfo(fx, 0); info.Name != "echo" || info.Params.(filter.EchoFilterSettings).WetDryMix != 0.3 {
		t.Fatal("surplus bytes prevented parameter restoration", info)
	}

	unsupported := append([]byte(nil), valid...)
	unsupported[0] = 1
	for _, state := range [][]byte{nil, valid[:23], unsupported} {
		fx.Data = state
		info := common.PluginInfo(fx, 0)
		if info.Name != "echo" || info.Params.(filter.EchoFilterSettings).WetDryMix != 0.5 {
			t.Fatal("invalid state should retain Echo defaults", info)
		}
	}
}

func TestITInstrumentEchoSlot(t *testing.T) {
	inst := itfile.IMPIInstrument{MidiChannel: 0x82}
	inst.NoteSampleKeyboard[60] = itfile.NoteSample{Note: 60, Sample: 1}
	plugins := map[int]filter.Info{1: {Name: "echo", Params: filter.EchoFilterSettings{WetDryMix: 1}}}
	samples := []itfile.FullSample{{Header: itfile.Sample{Length: 1}}}
	converted, err := convertITInstrumentToInstrument(&inst, itPeriod.LinearConverter, samples, convertITInstrumentSettings{}, plugins, nil)
	if err != nil {
		t.Fatal(err)
	}

	if got := converted[0].Inst.Static; got.PluginSlot != 2 || got.PluginFilter.Name != "" {
		t.Fatalf("instrument slot %d, per-voice filter %q",
			got.PluginSlot,
			got.PluginFilter.Name)
	}
}

func TestITFilterEnableBits(t *testing.T) {
	for _, test := range []struct {
		cutoff, resonance, flags byte
		enabled                  bool
	}{
		{0x90, 0, 0, true},
		{0, 0x90, 0, true},
		{0x10, 0x7f, 0, false},
		{0, 0, 0, false},
		{0, 0, 1, false},
		{0, 0, 0x81, true},
	} {
		inst := itfile.IMPIInstrument{InitialFilterCutoff: test.cutoff, InitialFilterResonance: test.resonance}
		inst.PitchEnvelope.Flags = itfile.EnvelopeFlags(test.flags)
		inst.NoteSampleKeyboard[60] = itfile.NoteSample{Note: 60, Sample: 1}
		samples := []itfile.FullSample{{Header: itfile.Sample{Length: 1}}}
		converted, err := convertITInstrumentToInstrument(&inst, itPeriod.LinearConverter, samples, convertITInstrumentSettings{}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}

		if info := converted[0].Inst.GetVoiceFilterInfo(); (info.Name == "itresonant") != test.enabled {
			t.Fatalf("cutoff=%02X resonance=%02X: filter %q",
				test.cutoff,
				test.resonance,
				info.Name)
		}
	}
}

func TestITOffsetWriterVersion(t *testing.T) {
	for _, version := range []uint16{0x100, 0x1ff, 0x200, 0x215} {
		var file itfile.File
		file.Head.TrackerVersion = version
		data, err := convertItFileToTypedSong[period.Amiga](&file, nil, false, nil)
		if err != nil {
			t.Fatal(err)
		}

		if data.ChannelSettings[0].Memory.Shared.IgnoreHighOffset != (version < 0x200) {
			t.Fatalf("wrong SAx handling for writer %04X",
				version)
		}
	}
}

func TestITInstrumentPan(t *testing.T) {
	for _, test := range []struct {
		instrument itfile.PanValue
		sample     itfile.SamplePanValue
		want       itPanning.Panning
	}{
		{32, 32, 128},
		{0, 32, 0},
		{64, 32, 256},
		{35, 32, 140},
		{32, 0x80 | 48, 192},
		{0x80 | 32, 32, 64},
		{0x80 | 32, 0x80 | 48, 192},
	} {
		var file itfile.File
		file.Head.Flags = itfile.IMPMFlagStereo | itfile.IMPMFlagUseInstruments | itfile.IMPMFlagLinearSlides
		file.Head.TrackerVersion = 0x5116
		file.Head.ChannelPan[0] = 16
		file.Samples = []itfile.FullSample{itConstantSample(64)}
		file.Samples[0].Header.DefaultPan = test.sample
		inst := &itfile.IMPIInstrument{GlobalVolume: 128, DefaultPan: test.instrument}
		inst.NoteSampleKeyboard[60] = itfile.NoteSample{Note: 60, Sample: 1}
		file.Instruments = []itfile.IMPIIntf{inst}
		player := itPitchPlayer(t, &file, 3, []byte{
			0x81, 3, 60, 1, 0,
			0x81, 11, 60, 1, 'S' - '@', 0x83, 0,
			0x81, 11, 60, 1, 'X' - '@', 201, 0,
		})
		out := sampler.NewSampler(44100, 2, 1, nil)

		reader := player.(interface {
			GetChannelPan(index.Channel) (itPanning.Panning, error)
		})
		for row, want := range []itPanning.Panning{test.want, 51, 201} {
			for range 3 {
				if err := player.Tick(out); err != nil {
					t.Fatal(err)
				}

				if pan, err := reader.GetChannelPan(0); err != nil || pan != want {
					t.Errorf("row %d instrument %02x sample %02x: pan %d (%v), want %d",
						row,
						test.instrument,
						test.sample,
						pan,
						err,
						want)
				}
			}
		}
	}
}

func TestITHeaderAndSamplePan(t *testing.T) {
	for _, test := range []struct {
		raw  byte
		want itPanning.Panning
	}{
		{0, 0},
		{32, 128},
		{64, 256},
	} {
		var file itfile.File
		file.Head.Flags = itfile.IMPMFlagStereo
		file.Head.ChannelPan[0] = itfile.PanValue(test.raw | 0x80)
		data, err := convertItFileToTypedSong[period.Amiga](&file, nil, false, nil)
		if err != nil {
			t.Fatal(err)
		}

		if ch := data.ChannelSettings[0]; !ch.Muted || ch.GetInitialPanning() != test.want {
			t.Fatalf("header pan %d: muted=%t pan=%d",
				test.raw,
				ch.Muted,
				ch.GetInitialPanning())
		}

		for _, flag := range []byte{0, 0x80} {
			var sample itfile.FullSample
			sample.Header.Length = 1
			sample.Header.DefaultPan = itfile.SamplePanValue(flag | test.raw)
			var inst instrument.Instrument[period.Amiga, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]
			var pcm instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning]
			if err := addSampleInfoToConvertedInstrument(&inst, &pcm, &sample, 1, convertITInstrumentSettings{}, nil); err != nil {
				t.Fatal(err)
			}

			if pan, set := pcm.Panning.Get(); set != (flag != 0) || set && pan != test.want {
				t.Fatalf("sample pan %02X: set=%t pan=%d",
					sample.Header.DefaultPan,
					set,
					pan)
			}
		}
	}
}

func TestConvertPanEnvValueScalesToPanRange(t *testing.T) {
	tests := []struct {
		in   int8
		want itPanning.Panning
	}{
		{-32, 0},
		{0, itPanning.DefaultPanning},
		{32, itPanning.MaxPanning},
	}

	for _, tt := range tests {
		got := convertPanEnvValue(tt.in)
		if got != tt.want {
			t.Fatalf("convertPanEnvValue(%d) = %d, want %d", tt.in, got, tt.want)
		}
	}
}
