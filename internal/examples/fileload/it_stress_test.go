package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/format/it/layout"
	itPan "github.com/gotracker/playback/format/it/panning"
	itSettings "github.com/gotracker/playback/format/it/settings"
	itSystem "github.com/gotracker/playback/format/it/system"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/output"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/plugin"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice/envelope"
	"github.com/gotracker/playback/voice/fadeout"
	"github.com/gotracker/playback/voice/loop"
	"github.com/gotracker/playback/voice/pcm"
)

type itWorkload struct {
	channels  int
	speed     int
	noteRows  int
	envelopes bool
	retrigger bool
}

func stressEnvelope[Value ~uint8 | ~int8 | ~uint16](values ...Value) envelope.Envelope[Value] {
	length := 2 * (len(values) - 1)
	result := envelope.Envelope[Value]{
		Enabled: true, Length: length,
		Loop: &loop.Normal{Settings: loop.Settings{End: length}}, Sustain: &loop.Disabled{},
	}

	for idx, value := range values {
		result.Values = append(result.Values, envelope.Point[Value]{Pos: 2 * idx, Y: value, Length: 2})
	}

	return result
}

func (work itWorkload) song() *layout.Song[period.Linear] {
	var data layout.Song[period.Linear]
	data.System = itSystem.ITSystem
	data.MS = itSettings.GetMachineSettings[period.Linear]()
	data.InitialBPM, data.InitialTempo = 125, work.speed
	data.GlobalVolume, data.MixingVolume = 128, 32
	data.OrderList = []index.Pattern{0}
	shared := &channel.SharedMemory{ResetMemoryAtStartOfOrder0: true}
	for slot := range work.channels {
		data.ChannelSettings = append(data.ChannelSettings, layout.ChannelSetting{
			Enabled:          true,
			OutputChannelNum: slot,
			InitialVolume:    32,
			ChannelVolume:    96,
			PanEnabled:       true,
			InitialPanning:   itPan.Panning(8 + (slot*17)%48),
			Memory:           channel.Memory{Shared: shared},
		})
	}

	const sampleFrames = 257
	for idx := range 4 * work.channels {
		raw := make([]byte, sampleFrames*2)
		for frame := range sampleFrames {
			raw[2*frame] = byte(frame*(idx+1) + idx)
			raw[2*frame+1] = byte(frame*11 - idx*7)
		}

		payload := &instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning]{
			Sample:  pcm.NewSample(raw, sampleFrames, 2, pcm.SampleDataFormat8BitSigned),
			Loop:    &loop.Normal{Settings: loop.Settings{Begin: 1, End: sampleFrames}},
			FadeOut: fadeout.Settings{Mode: fadeout.ModeAlwaysActive, Amount: 1.0 / 64},
		}

		inst := &instrument.Instrument[period.Linear, itVolume.FineVolume, itVolume.Volume, itPan.Panning]{Inst: payload, SampleRate: 8363}
		inst.Static.ID = channel.SampleID{InstID: uint8(idx + 1), SampID: uint8(idx)}
		inst.Static.Volume = 16
		inst.Static.PC = data.MS.PeriodConverter
		inst.Static.AutoVibrato.PC = inst.Static.PC
		inst.Static.AutoVibrato.FactoryName = "vibrato"
		inst.Static.NewNoteAction = note.ActionRelease
		if idx%2 == 1 {
			inst.Static.NewNoteAction = note.ActionFadeout
		}

		if work.envelopes {
			payload.VolEnv = stressEnvelope[itVolume.Volume](56, 40, 60, 18, 38, 22, 50, 32, 56)
			payload.PanEnv = stressEnvelope[itPan.Panning](32, 16, 44, 28, 48, 18, 36, 24, 32)
			payload.PitchFiltMode = idx%2 == 0
			payload.PitchFiltEnv = stressEnvelope[int8](0, 8, -5, 3, -9, 11, 7, -3, 0)
			inst.Static.VoiceFilter = filter.Info{Name: "itresonant", Params: filter.ITResonantFilterParams{
				Cutoff: 0xc0, Resonance: 0xa0, ExtendedFilterRange: true, Highpass: idx%2 == 1,
			}}
		}

		data.Instruments = append(data.Instruments, inst)
	}

	pattern := make(song.Pattern, 64)
	for rowNum := range pattern {
		row := make(layout.Row[period.Linear], work.channels)
		for slot := range row {
			if rowNum%work.noteRows == 0 {
				row[slot] = channel.Data[period.Linear]{
					What:       itfile.ChannelDataFlagNote | itfile.ChannelDataFlagInstrument,
					Note:       itfile.Note(48 + (rowNum+slot)%24),
					Instrument: uint8(1 + slot + work.channels*((rowNum/work.noteRows)%4)),
				}
			}

			if work.retrigger {
				row[slot].What |= itfile.ChannelDataFlagCommand
				row[slot].Effect, row[slot].EffectParameter = 'Q'-'@', 1
			}
		}

		pattern[rowNum] = row
	}

	data.Patterns = []song.Pattern{pattern}
	return &data
}

func (work itWorkload) player(tb testing.TB) machine.MachineTicker {
	tb.Helper()
	var user settings.UserSettings
	user.Reset()
	player, err := machine.NewMachine(work.song(), user)
	if err != nil {
		tb.Fatal(err)
	}

	return player
}

func TestITBackgroundResampling(t *testing.T) {
	render := func(background, overrides bool, global *sampling.Resampler) []mixing.StereoFrame {
		data := (itWorkload{channels: 1, speed: 2, noteRows: 1}).song()
		data.Instruments[0].Static.NewNoteAction = note.ActionContinue
		if overrides {
			data.Resampler = sampling.NewResampler(sampling.Cubic)
			data.Instruments[0].Static.Resampler = sampling.NewResampler(sampling.Nearest)
			data.Instruments[1].Static.Resampler = sampling.NewResampler(sampling.SINC8)
		}

		player, err := machine.NewMachine(data, settings.UserSettings{EnableNewNoteActions: true, Resampler: global})
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(8000)
		out.Stereo.Route = func(slot int, matrix mixing.StereoMatrix) mixing.StereoMatrix {
			if (slot != 0) == background {
				return matrix
			}

			return mixing.StereoMatrix{}
		}

		var frames []mixing.StereoFrame
		for tick := range 4 {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			if tick >= 2 {
				frames = append(frames, out.Stereo.Frames...)
			}
		}

		return frames
	}

	for _, background := range []bool{false, true} {
		mode := sampling.SINC8
		if background {
			mode = sampling.Nearest
		}

		want := render(background, false, sampling.NewResampler(mode))
		got := render(background, true, sampling.NewResampler(sampling.Linear))
		linear := render(background, false, sampling.NewResampler(sampling.Linear))
		if slices.Equal(want, linear) || !slices.Equal(got, want) {
			t.Fatalf("background=%t: voice did not retain mode %d across instrument switch",
				background,
				mode)
		}

		if !slices.Equal(linear, render(background, true, sampling.NewResamplerOverride(sampling.Linear))) {
			t.Fatalf("background=%t: explicit interpolation did not override both metadata levels",
				background)
		}
	}
}

func TestITPortaSharedSample(t *testing.T) {
	makePlayer := func(change bool) machine.MachineTicker {
		data := (itWorkload{channels: 1, speed: 2, noteRows: 64}).song()
		first, second := data.Instruments[0], data.Instruments[1]
		second.Static.ID = channel.SampleID{InstID: 2, SampID: 0}
		original := first.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning])
		shared := *original
		shared.VolEnv = stressEnvelope[itVolume.Volume](64, 64, 16, 48, 56)
		second.Inst = &shared
		firstCell := &data.Patterns[0][0].(layout.Row[period.Linear])[0]
		slide := &data.Patterns[0][1].(layout.Row[period.Linear])[0]
		*slide = *firstCell
		slide.Note++
		slide.What |= itfile.ChannelDataFlagCommand
		slide.Effect, slide.EffectParameter = 'G'-'@', 0x3a
		if change {
			original.VolEnv = stressEnvelope[itVolume.Volume](64, 64, 64, 64, 64)
			firstCell.What |= itfile.ChannelDataFlagCommand
			firstCell.Effect, firstCell.EffectParameter = 'G'-'@', 0x3a
			slide.Instrument = 2
		} else {
			original.VolEnv = shared.VolEnv
		}

		player, err := machine.NewMachine(data, settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		return player
	}

	player, control := makePlayer(true), makePlayer(false)
	out, ref := pullOutput(8000), pullOutput(8000)
	for tick := range 7 {
		if err := errors.Join(player.Tick(out), control.Tick(ref)); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(out.Stereo.Frames, ref.Stereo.Frames) || out.Stereo.Frames[50] == (mixing.StereoFrame{}) {
			t.Fatalf("tick %d: shared sample changed phase or lost its envelope position",
				tick)
		}
	}
}

func TestITVolumeRamps(t *testing.T) {
	const channels = 8
	var reference [17][]mixing.StereoFrame
	for _, mode := range []string{"scalar", "block", "workers", "premix", "premix-workers"} {
		data := (itWorkload{channels: channels, speed: 2, noteRows: 1}).song()
		data.SampleMix = &song.SampleMix{PreAmp: 1}
		data.Patterns[0][5].(layout.Row[period.Linear])[0] = channel.Data[period.Linear]{What: itfile.ChannelDataFlagNote, Note: 254}
		for _, row := range data.Patterns[0][7:9] {
			clear(row.(layout.Row[period.Linear]))
		}

		for idx, inst := range data.Instruments {
			payload := inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning])
			payload.Sample = pcm.NewSample([]byte{64, 64, 64, 64, 64, 64, 64, 64}, 4, 2, pcm.SampleDataFormat8BitSigned)
			payload.Loop = &loop.Normal{Settings: loop.Settings{End: 4}}
			inst.Static.NewNoteAction = note.ActionCut
			if idx%channels != 0 || idx/channels%2 != 0 {
				inst.Static.Volume = 0
			}
		}

		player, err := machine.NewMachine(data, settings.UserSettings{EnableNewNoteActions: true, MixProfile: panning.Compatible})
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(44100)
		out.Stereo.DisableBlockVoices = mode == "scalar"
		var stats mixing.Telemetry
		var premix mixing.MixBuffer
		if mode == "premix" || mode == "premix-workers" {
			out = sampler.NewSampler(44100, 2, 0.5, func(block *output.PremixData) {
				premix.Flatten(block.SamplesLen, block.Data)
				for frame := range premix {
					premix[frame] = premix[frame].Apply(block.MixerVolume)
				}
			})
			out.ReusePremix = mode == "premix-workers"
			out.Mixer().Telemetry = &stats
		} else {
			out.Stereo.Telemetry = &stats
		}

		if mode == "workers" || mode == "premix-workers" {
			out.Workers = voiceWorkers(t, 2, 2*channels, 882)
		}

		controls := player.(interface {
			SetGlobalVolume(itVolume.FineVolume) error
			SetMixingVolume(volume.Volume) error
		})
		for tick := range reference {
			if tick >= 13 {
				global := [...]itVolume.FineVolume{0, 64, 128, 128}
				if err := controls.SetGlobalVolume(global[tick-13]); err != nil {
					t.Fatal(err)
				}

				if tick == 16 {
					if err := controls.SetMixingVolume(0.5); err != nil {
						t.Fatal(err)
					}
				}
			}

			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			if out.Stereo == nil {
				if len(premix) != len(reference[tick]) {
					t.Fatalf("%s: unexpected frame count",
						mode)
				}

				for index, sample := range premix {
					if (mixing.StereoFrame{sample.Get(0), sample.Get(1)}) != reference[tick][index] {
						t.Fatalf("%s tick %d frame %d: got %v, want %v",
							mode,
							tick,
							index,
							sample,
							reference[tick][index])
					}
				}

				continue
			}

			frames := out.Stereo.Frames
			if mode == "scalar" {
				reference[tick] = slices.Clone(frames)
			} else if !slices.Equal(frames, reference[tick]) {
				t.Fatalf("%s tick %d: different ramp output",
					mode,
					tick)
			}

			switch tick {
			case 0, 4, 8:
				if frames[0][0] <= 0 || frames[0][0] >= frames[14][0] || frames[14][0] >= frames[15][0] || frames[15] != frames[160] {
					t.Fatalf("tick %d: expected a 16-frame attack",
						tick)
				}

			case 2, 6, 10:
				if frames[0][0] <= frames[40][0] || frames[40][0] <= 0 || frames[41][0] >= 0 || frames[42][0] != frames[41][0]*255/256 || frames[160][0] <= frames[42][0] {
					t.Fatalf("tick %d: expected a 42-frame cut, got %v %v %v",
						tick,
						frames[0],
						frames[40],
						frames[41])
				}

			case 3, 7, 11:
				last := reference[tick-1][881]
				if last[0]*mixing.MixScale != -490 || frames[0][0]*mixing.MixScale != -488 || frames[881] != (mixing.StereoFrame{}) {
					t.Fatalf("cut offset at tick %d: %v to %v, ended at %v",
						tick,
						last[0]*mixing.MixScale,
						frames[0][0]*mixing.MixScale,
						frames[881])
				}

			case 13:
				if frames[0][0] <= frames[40][0] || frames[40][0] <= 0 || frames[42] != (mixing.StereoFrame{}) || frames[881] != (mixing.StereoFrame{}) {
					t.Fatal("global fade to zero truncated or leaked")
				}

			case 14, 15:
				if frames[0][0] <= 0 || frames[14][0] >= frames[15][0] || frames[15] != frames[881] {
					t.Fatalf("tick %d: global fade did not rise for 16 frames",
						tick)
				}

			case 16:
				if frames[0] != reference[14][881] || frames[0] != frames[881] {
					t.Fatal("output master alone must not ramp")
				}
			}
		}

		if out.Workers != nil && stats.WorkerVoices == 0 {
			t.Fatal("worker path not exercised")
		}
	}
}

func TestITPanRampTiming(t *testing.T) {
	data := (itWorkload{channels: 1, speed: 2, noteRows: 64}).song()
	data.SampleMix = &song.SampleMix{PreAmp: 1}
	data.MixProfile = panning.Compatible
	data.ChannelSettings[0].InitialPanning = 0
	pattern := data.Patterns[0]
	pattern[1].(layout.Row[period.Linear])[0] = channel.Data[period.Linear]{What: itfile.ChannelDataFlagCommand, Effect: 'X' - '@', EffectParameter: 128}
	pattern[2].(layout.Row[period.Linear])[0] = channel.Data[period.Linear]{What: itfile.ChannelDataFlagCommand, Effect: 'P' - '@', EffectParameter: 0x0f}
	pattern[3].(layout.Row[period.Linear])[0] = channel.Data[period.Linear]{What: itfile.ChannelDataFlagNote | itfile.ChannelDataFlagCommand, Note: 255, Effect: 'S' - '@', EffectParameter: 0x8c}
	payload := data.Instruments[0].Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning])
	payload.VolEnv = stressEnvelope[itVolume.Volume](64, 64, 64, 64, 64)
	payload.Sample = pcm.NewSample([]byte{64, 64, 64, 64}, 4, 1, pcm.SampleDataFormat8BitSigned)
	payload.Loop = &loop.Normal{Settings: loop.Settings{End: 4}}
	player, err := machine.NewMachine(data, settings.UserSettings{})
	if err != nil {
		t.Fatal(err)
	}

	out := pullOutput(44100)
	out.StereoSeparation = 1
	for tick := range 7 {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		frames := out.Stereo.Frames
		switch tick {
		case 2:
			if frames[0][1] <= 0 || frames[14][1] >= frames[15][1] || frames[15][0] != frames[15][1] || frames[15] != frames[881] {
				t.Fatal("X80 should reach center after 16 frames")
			}

		case 5:
			if frames[128][1] <= frames[16][1] || frames[128][1] >= frames[800][1] || frames[128][0] <= frames[800][0] {
				t.Fatal("pan slide should continue across blocks")
			}

		case 6:
			if frames[14][1] >= frames[15][1] || frames[15][1] <= frames[15][0] || frames[15] != frames[881] {
				t.Fatal("S8C on key-off should finish panning in 16 frames")
			}
		}
	}
}

func TestITRampSilence(t *testing.T) {
	data := (itWorkload{channels: 1, speed: 6, noteRows: 64}).song()
	data.SampleMix = &song.SampleMix{PreAmp: 1}
	data.MixProfile = panning.Compatible
	player, err := machine.NewMachine(data, settings.UserSettings{})
	if err != nil {
		t.Fatal(err)
	}

	control := player.(interface {
		SetChannelMute(index.Channel, bool) error
		SetChannelVolumeActive(index.Channel, bool) error
	})
	out := pullOutput(8000)
	for tick := range 5 {
		if err := errors.Join(control.SetChannelMute(0, tick == 1), control.SetChannelVolumeActive(0, tick != 3)); err != nil {
			t.Fatal(err)
		}

		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		if silent := slices.Equal(out.Stereo.Frames, make([]mixing.StereoFrame, 160)); silent != (tick == 1 || tick == 3) {
			t.Fatalf("tick %d: silent=%t",
				tick,
				silent)
		}
	}
}

func TestITSilentPastNoteOffset(t *testing.T) {
	data := (itWorkload{channels: 1, speed: 1, noteRows: 1}).song()
	data.SampleMix = &song.SampleMix{PreAmp: 1}
	data.ChannelSettings[0].InitialPanning = 128
	data.Instruments[0].Static.NewNoteAction = note.ActionContinue
	data.Instruments[1].Static.Volume = 0
	payload := data.Instruments[0].Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning])
	payload.Sample = pcm.NewSample([]byte{64, 64, 64, 64}, 4, 1, pcm.SampleDataFormat8BitSigned)
	payload.Loop = &loop.Normal{Settings: loop.Settings{End: 4}}
	player, err := machine.NewMachine(data, settings.UserSettings{EnableNewNoteActions: true, MixProfile: panning.Compatible})
	if err != nil {
		t.Fatal(err)
	}

	out := sampler.NewSampler(44100, 2, 1, nil)
	out.Stereo = &mixing.StereoMixer{}
	if err := player.Tick(out); err != nil {
		t.Fatal(err)
	}

	last := out.Stereo.Frames[len(out.Stereo.Frames)-1]
	if last[0] <= 0 || last[0] != last[1] {
		t.Fatalf("expected positive centered outgoing sample, got %v",
			last)
	}

	control := player.(interface {
		SetChannelMixingVolume(index.Channel, itVolume.FineVolume) error
	})
	if err := control.SetChannelMixingVolume(0, 0); err != nil {
		t.Fatal(err)
	}

	if err := player.Tick(out); err != nil {
		t.Fatal(err)
	}

	units := int(last[0] * mixing.MixScale)
	for frame, pair := range out.Stereo.Frames {
		units = units * 255 / 256
		want := volume.Volume(units) / mixing.MixScale
		if pair != (mixing.StereoFrame{want, want}) {
			t.Fatalf("frame %d: got %v, want only the previous sample offset %g",
				frame,
				pair,
				want)
		}
	}
}

func TestITOutgoingNoteAction(t *testing.T) {
	for _, test := range []struct {
		outgoing, incoming note.Action
		override           bool
		continues          bool
	}{
		{note.ActionContinue, note.ActionCut, false, true},
		{note.ActionCut, note.ActionContinue, false, false},
		{note.ActionCut, note.ActionCut, true, true},
	} {
		work := itWorkload{channels: 1, speed: 3, noteRows: 64}
		data := work.song()
		data.Instruments[0].Static.NewNoteAction = test.outgoing
		data.Instruments[1].Static.NewNoteAction = test.incoming
		data.Instruments[1].Static.Volume = 0
		if test.override {
			data.Patterns[0][1] = layout.Row[period.Linear]{{What: itfile.ChannelDataFlagCommand, Effect: 'S' - '@', EffectParameter: 0x74}}
		}

		data.Patterns[0][2] = layout.Row[period.Linear]{{What: itfile.ChannelDataFlagNote | itfile.ChannelDataFlagInstrument, Note: 66, Instrument: 2}}
		var user settings.UserSettings
		user.Reset()
		user.EnableNewNoteActions = true
		player, err := machine.NewMachine(data, user)
		if err != nil {
			t.Fatal(err)
		}

		control := work.player(t)
		out, ref := pullOutput(8000), pullOutput(8000)
		for tick := 0; tick < 12; tick++ {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			if err := control.Tick(ref); err != nil {
				t.Fatal(err)
			}

			if tick >= 6 && !test.continues {
				clear(ref.Stereo.Frames)
			}

			if !slices.Equal(out.Stereo.Frames, ref.Stereo.Frames) {
				t.Fatalf("outgoing %v incoming %v S74=%t tick %d: unexpected past-note audio",
					test.outgoing,
					test.incoming,
					test.override,
					tick)
			}
		}
	}
}

func TestITEnvelopeTriggerPause(t *testing.T) {
	data := (itWorkload{channels: 1, speed: 1, noteRows: 64}).song()
	payload := data.Instruments[0].Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning])
	payload.Sample = pcm.NewSample([]byte{64, 64, 64, 64}, 4, 1, pcm.SampleDataFormat8BitSigned)
	payload.Loop = &loop.Normal{Settings: loop.Settings{End: 4}}
	payload.VolEnv = stressEnvelope[itVolume.Volume](16, 48, 64)
	for row, command := range map[int]channel.DataEffect{0: 0x77, 2: 0x78, 4: 0x77, 6: 0x78} {
		cell := &data.Patterns[0][row].(layout.Row[period.Linear])[0]
		cell.What |= itfile.ChannelDataFlagCommand
		cell.Effect, cell.EffectParameter = 'S'-'@', command
	}

	player, err := machine.NewMachine(data, settings.UserSettings{})
	if err != nil {
		t.Fatal(err)
	}

	out := pullOutput(8000)
	var initial volume.Volume
	for tick, gain := range []volume.Volume{1, 1, 0.25, 0.5, 0.5, 0.5, 0.75} {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		got := out.Stereo.Frames[0][0]
		if tick == 0 {
			initial = got
		}

		if initial == 0 || math.Abs(float64(got-initial*gain)) > 1e-7 {
			t.Fatalf("tick %d: got %v want %v",
				tick,
				got,
				initial*gain)
		}
	}
}

func TestITFadeNote(t *testing.T) {
	for _, command := range []itfile.Note{0, 253, 254, 255} {
		data := (itWorkload{channels: 1, speed: 1, noteRows: 64}).song()
		payload := data.Instruments[0].Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning])
		payload.Sample = pcm.NewSample([]byte{64, 64, 64, 64, 64, 32, 16, 0}, 8, 1, pcm.SampleDataFormat8BitSigned)
		payload.SustainLoop = &loop.Normal{Settings: loop.Settings{End: 4}}
		payload.Loop = &loop.Disabled{}
		payload.FadeOut.Amount = 0.25
		if command != 0 {
			data.Patterns[0][1] = layout.Row[period.Linear]{{What: itfile.ChannelDataFlagNote, Note: command}}
		}

		player, err := machine.NewMachine(data, settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(8000)
		var initial volume.Volume
		for tick := 0; tick < 6; tick++ {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			got := out.Stereo.Frames[0][0]
			if tick == 0 {
				initial = got
			}

			want := initial
			if tick > 0 && command == 253 {
				want *= 1 - volume.Volume(tick-1)*0.25
			} else if (tick > 0 && command == 254) || (tick > 1 && command == 255) {
				want = 0
			}

			if tick == 1 && command == 255 && out.Stereo.Frames[len(out.Stereo.Frames)-1][0] != 0 {
				t.Fatal("note-off did not finish the released sample tail")
			}

			if initial == 0 || math.Abs(float64(got-want)) > 1e-7 {
				t.Fatalf("note %d tick %d: gain %v, want %v",
					command,
					tick,
					got,
					want)
			}
		}
	}
}

func TestITCurrentTick(t *testing.T) {
	type controller = machine.Machine[period.Linear, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPan.Panning]
	var reference [6][]mixing.StereoFrame
	for _, mode := range []string{"plain", "scalar", "block", "worker", "virtual"} {
		channels := 2
		if mode == "worker" {
			channels = 8
		}

		data := (itWorkload{channels: channels, speed: 3, noteRows: 64}).song()
		payload := data.Instruments[0].Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning])
		payload.Sample = sequenceSample(1)
		payload.Loop = &loop.Normal{Settings: loop.Settings{End: 509}}
		payload.VolEnv = stressEnvelope[itVolume.Volume](64, 48, 32, 48, 64)
		for _, inst := range data.Instruments[1:channels] {
			other := inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning])
			other.Sample = pcm.NewSample(make([]byte, 257), 257, 1, pcm.SampleDataFormat8BitSigned)
		}

		data.ChannelSettings[0].InitialPanning = itPan.FromPan64(32)
		data.Instruments[0].Static.Volume = 32
		var user settings.UserSettings
		user.Reset()
		winner := 0
		if mode == "virtual" {
			user.VoiceBudget = settings.VoiceBudget{MaxPhysical: 1, HoldTicks: 1, Priority: func(slot int) int {
				if slot == winner {
					return 1
				}
				return 0
			}}
		}

		player, err := machine.NewMachine(data, user)
		if err != nil {
			t.Fatal(err)
		}

		control := player.(controller)
		out := pullOutput(8000)
		out.StereoSeparation = 1
		out.Stereo.DisableBlockVoices = mode == "plain" || mode == "scalar"
		var stats mixing.Telemetry
		out.Stereo.Telemetry = &stats
		if mode == "worker" {
			out.Workers = voiceWorkers(t, 2, channels, 160)
		}

		for tick := range reference {
			if mode != "plain" {
				switch tick {
				case 1:
					winner = 1
					if err := errors.Join(control.SetChannelPeriodDelta(0, 32), control.SetChannelVolumeDelta(0, -8), control.SetChannelPanningDelta(0, 32)); err != nil {
						t.Fatal(err)
					}
				case 2:
					winner = 0
				case 3:
					if err := control.SetChannelPanningDelta(0, 0); err != nil {
						t.Fatal(err)
					}
				}
			}

			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			got := out.Stereo.Frames
			switch mode {
			case "plain":
				reference[tick] = slices.Clone(got)
			case "scalar":
				if tick == 1 && (got[0] == reference[tick][0] || got[0][0] >= reference[tick][0][0] || got[0][0] >= got[0][1]) {
					t.Fatalf("late volume or pan change: %v vs %v",
						got[0],
						reference[tick][0])
				}

				if tick == 3 && (slices.Equal(got, reference[tick]) || math.Abs(float64(got[0][0]-got[0][1])) > 0.001) {
					t.Fatalf("pitch did not advance or pan did not reset: %v",
						got[0])
				}

				reference[tick] = slices.Clone(got)
			default:
				if mode == "virtual" && winner == 1 {
					if stats.Voices.Virtual != 1 || !slices.Equal(got, make([]mixing.StereoFrame, len(got))) {
						t.Fatal("expected silent virtual tick")
					}
				} else if !slices.Equal(got, reference[tick]) {
					t.Fatalf("%s tick %d: first frame %v, want %v",
						mode,
						tick,
						got[0],
						reference[tick][0])
				}
			}
		}

		if mode == "worker" && stats.BackgroundVoices == 0 {
			t.Fatal("worker path not exercised")
		}
	}
}

func TestITTremorPlayback(t *testing.T) {
	for _, envelopes := range []bool{false, true} {
		t.Run(fmt.Sprintf("envelopes=%t", envelopes), func(t *testing.T) {
			testITTremorPlayback(t, envelopes)
		})
	}
}

func testITTremorPlayback(t *testing.T, envelopes bool) {
	for _, test := range []struct {
		old   bool
		param channel.DataEffect
		want  string
	}{
		{false, 0x23, "++...+" + "+...++" + "++++++" + "...++."},
		{true, 0x23, "+++..." + ".+++.." + "++++++" + "..+++."},
		{false, 0x02, "+..+.."}, {true, 0x02, "+...+."},
		{false, 0x20, "++.++."}, {true, 0x20, "+++.++"},
	} {
		work := itWorkload{channels: 1, speed: 6, noteRows: 3, envelopes: envelopes}
		data := work.song()
		data.ChannelSettings[0].Memory.Shared.OldEffectMode = test.old
		for _, row := range []int{0, 1, 3} {
			cell := &data.Patterns[0][row].(layout.Row[period.Linear])[0]
			cell.What |= itfile.ChannelDataFlagCommand
			cell.Effect = 'I' - '@'
			if row == 0 {
				cell.EffectParameter = test.param
			}
		}

		var user settings.UserSettings
		user.Reset()
		user.EnableNewNoteActions = false
		player, err := machine.NewMachine(data, user)
		if err != nil {
			t.Fatal(err)
		}

		control, err := machine.NewMachine(work.song(), user)
		if err != nil {
			t.Fatal(err)
		}

		out, ref := pullOutput(8000), pullOutput(8000)
		for tick, state := range test.want {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			if err := control.Tick(ref); err != nil {
				t.Fatal(err)
			}

			if state == '.' {
				clear(ref.Stereo.Frames)
			}

			if !slices.Equal(out.Stereo.Frames, ref.Stereo.Frames) {
				t.Fatalf("I%02X old=%t tick %d: want %c with continuous cursor",
					test.param,
					test.old,
					tick,
					state)
			}
		}
	}
}

func TestITOffsetFirstFrame(t *testing.T) {
	data := (itWorkload{channels: 1, speed: 1, noteRows: 64}).song()
	raw := make([]byte, 0x11000)
	raw[0x10200], raw[0x200] = 64, 192
	payload := data.Instruments[0].Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning])
	payload.Sample = pcm.NewSample(raw, len(raw), 1, pcm.SampleDataFormat8BitSigned)
	payload.Loop = &loop.Disabled{}
	for row, param := range []channel.DataEffect{0xa1, 2, 0, 0xa0, 0} {
		cell := &data.Patterns[0][row].(layout.Row[period.Linear])[0]
		*cell = channel.Data[period.Linear]{What: itfile.ChannelDataFlagCommand, Effect: 'S' - '@', EffectParameter: param}
		if row != 0 && row != 3 {
			cell.What |= itfile.ChannelDataFlagNote | itfile.ChannelDataFlagInstrument
			cell.Note, cell.Instrument, cell.Effect = 60, 1, 'O'-'@'
		}
	}

	player, err := machine.NewMachine(data, settings.UserSettings{})
	if err != nil {
		t.Fatal(err)
	}

	out := pullOutput(8000)
	for row, sign := range []int{0, 1, 1, 0, -1} {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		if value := out.Stereo.Frames[0][0]; sign != 0 && value*volume.Volume(sign) <= 0 {
			t.Fatalf("row %d: first frame %v, want sign %d",
				row,
				value,
				sign)
		}
	}
}

func TestITUnmappedCell(t *testing.T) {
	work := itWorkload{channels: 1, speed: 2, noteRows: 64}
	data := work.song()
	data.InstrumentNoteMap = map[uint8]layout.SemitoneSamples{1: {48: layout.NewSemitoneSample(0, 48)}, 2: {48: layout.NewSemitoneSample(1, 48)}}
	for row := 1; row <= 2; row++ {
		cell := &data.Patterns[0][row].(layout.Row[period.Linear])[0]
		cell.What = itfile.ChannelDataFlagInstrument | itfile.ChannelDataFlagCommand
		cell.Instrument, cell.Effect = uint8(row), 'V'-'@'
		if row == 1 {
			cell.What |= itfile.ChannelDataFlagNote
			cell.Note = 0
		}
	}

	var user settings.UserSettings
	user.Reset()
	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	control := work.player(t)
	out, ref := pullOutput(8000), pullOutput(8000)
	for tick := range 6 {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		if err := control.Tick(ref); err != nil {
			t.Fatal(err)
		}

		if !slices.Equal(out.Stereo.Frames, ref.Stereo.Frames) {
			t.Fatalf("unmapped cell changed the sounding note or global volume at tick %d",
				tick)
		}
	}
}

func TestITDelayWithoutNoteContinues(t *testing.T) {
	work := itWorkload{channels: 1, speed: 6, noteRows: 64}
	data := work.song()
	cell := &data.Patterns[0][1].(layout.Row[period.Linear])[0]
	cell.What, cell.Effect, cell.EffectParameter = itfile.ChannelDataFlagCommand, 'S'-'@', 0xd0
	var user settings.UserSettings
	user.Reset()
	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	control := work.player(t)
	out, ref := pullOutput(8000), pullOutput(8000)
	for tick := 0; tick < 12; tick++ {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		if err := control.Tick(ref); err != nil {
			t.Fatal(err)
		}

		if !slices.Equal(out.Stereo.Frames, ref.Stereo.Frames) {
			t.Fatalf("SD0 changed ongoing audio on tick %d",
				tick)
		}
	}
}

func setITRowDelay(data *layout.Song[period.Linear], row int, param byte) {
	data.ChannelSettings = append(data.ChannelSettings, data.ChannelSettings[0])
	data.ChannelSettings[1].OutputChannelNum = 1
	delay := channel.Data[period.Linear]{What: itfile.ChannelDataFlagCommand, Effect: 19, EffectParameter: channel.DataEffect(param)}
	data.Patterns[0][row] = append(data.Patterns[0][row].(layout.Row[period.Linear]), delay)
}

func TestITDelayCut(t *testing.T) {
	for _, test := range []struct {
		param byte
		delay byte
		want  string
	}{
		{0x23, 0, "..+++.++++++"},
		{0x03, 0, "+++...++++++"},
		{0x20, 0, "..++++++++++"},
		{0x00, 0, "++++++++++++"},
		{0x47, 0, "....++++++++"},
		{0x72, 0, "......++++++"},
		{0x47, 0xe1, "....+++++++.++++++"},
		{0x23, 0xe1, "..+++...++++++++++"},
		{0x26, 0xe1, "..++++++++++++++++"},
		{0x43, 0x62, "....+++.++++++"},
	} {
		data := trackerSequence("it", []sequenceCell{{inst: 1, command: 0x1d, param: test.param}, {inst: 2}, {}}).(*layout.Song[period.Linear])
		if test.delay != 0 {
			setITRowDelay(data, 0, test.delay)
		}

		player, err := machine.NewMachine(data, settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		voices := player.(interface {
			VoiceAt(int) (machine.VoiceHandle, bool)
		})
		out := pullOutput(8000)
		for tick, gate := range test.want {
			if err := player.Tick(out); err != nil {
				t.Fatal(test, tick, err)
			}

			_, playing := voices.VoiceAt(0)
			audible := fmEnergy(out.Stereo.Frames) > 0
			if playing != (gate == '+') || audible != playing {
				t.Errorf("1D %02X delay %02X tick %d: playing=%t audible=%t want %s",
					test.param,
					test.delay,
					tick,
					playing,
					audible,
					test.want)
				break
			}
		}
	}
}

func TestITDelayCutLive(t *testing.T) {
	for _, param := range []byte{0x20, 0x02} {
		data := trackerSequence("it", []sequenceCell{{inst: 1}, {command: 0x1d, param: param}, {}})
		control := trackerSequence("it", []sequenceCell{{inst: 1}, {command: 19, param: 0xc2}, {}})
		got, want := renderSequence(t, data, 12), renderSequence(t, control, 12)
		for tick := range want {
			if !slices.Equal(got[tick], want[tick]) {
				t.Error("existing note differs from SC2", param, tick)
				break
			}
		}
	}

	play := func(command, param byte) [][]mixing.StereoFrame {
		data := trackerSequence("it", []sequenceCell{{inst: 1, command: command, param: param}, {}}).(*layout.Song[period.Linear])
		cell := &data.Patterns[0][0].(layout.Row[period.Linear])[0]
		cell.What |= itfile.ChannelDataFlagVolPan
		cell.VolPan = 96
		return renderSequence(t, data, 6)
	}

	got, want := play(0x1d, 0x23), play(19, 0xd2)
	for tick := range 5 {
		if !slices.Equal(got[tick], want[tick]) {
			t.Fatal("volume slide differs from SD2", tick)
		}
	}
	if fmEnergy(got[5]) != 0 || fmEnergy(want[5]) == 0 {
		t.Fatal("combined volume slide did not retain cut timing")
	}
}

func TestITDelayCutRepeat(t *testing.T) {
	slide := func(row int, param byte) [][]mixing.StereoFrame {
		rows := make([]sequenceCell, 3)
		rows[row] = sequenceCell{inst: 1, command: 0x1d, param: param}
		data := trackerSequence("it", rows).(*layout.Song[period.Linear])
		cell := &data.Patterns[0][row].(layout.Row[period.Linear])[0]
		cell.What |= itfile.ChannelDataFlagVolPan
		cell.VolPan = 96
		if row == 0 {
			setITRowDelay(data, row, 0xe1)
		}
		return renderSequence(t, data, 12)
	}

	late, control := slide(0, 0x72), slide(1, 0x12)
	for tick := range control {
		if !slices.Equal(late[tick], control[tick]) {
			t.Error("late volume slide", tick)
			break
		}
	}

	retrigger := func(repeat bool) [][]mixing.StereoFrame {
		data := trackerSequence("it", []sequenceCell{
			{inst: 1}, {inst: 1, command: 0x1d, param: 0x23}, {inst: 1, command: 19, param: 0xd2}, {},
		}).(*layout.Song[period.Linear])
		if repeat {
			setITRowDelay(data, 1, 0xe1)
		}
		return renderSequence(t, data, 18)
	}

	got, want := retrigger(true), retrigger(false)
	for tick := range want {
		if !slices.Equal(got[tick], want[tick]) {
			t.Fatal("repeated attack differs from fresh SD2", tick)
		}
	}
}

func TestITDelayCutMIDI(t *testing.T) {
	for _, override := range []bool{false, true} {
		for _, test := range []struct {
			param byte
			want  string
		}{
			{0x00, "+....."},
			{0x20, "..+..."},
			{0x23, "..+..-..+..."},
		} {
			data := trackerSequence("it", []sequenceCell{{inst: 1, command: 0x1d, param: test.param}, {}}).(*layout.Song[period.Linear])
			if test.param == 0x23 {
				setITRowDelay(data, 0, 0xe1)
			}
			saved := &filter.SavedPlugin{Shell: 17}
			copy(saved.Type[:], "PtsV")
			data.FilterPlugins = map[int]filter.Info{0: {Saved: saved}}
			host := &hostedInstrument{}
			us := settings.UserSettings{VST2Host: host}
			if override {
				us.InstrumentRoutes = map[int]uint32{1: 1}
			} else {
				data.Instruments[0].Inst = instrument.Plugin{MIDIChannel: 1}
				data.Instruments[0].Static.PluginSlot = 1
			}

			player, err := machine.NewMachine(data, us)
			if err != nil {
				t.Fatal(err)
			}
			defer player.(interface{ Close() error }).Close()
			out := pullOutput(8000)
			for tick, event := range test.want {
				before := len(host.events)
				if err := player.Tick(out); err != nil {
					t.Fatal(err)
				}
				messages := host.events[before:]
				if event == '.' && len(messages) == 0 {
					continue
				}
				if len(messages) == 1 && (event == '+' && messages[0][0] == 0x90 && messages[0][2] != 0 || event == '-' && messages[0][0] == 0x80) {
					continue
				}
				t.Error("MIDI events", override, test, tick, messages)
				break
			}
		}
	}
}

func TestITNoteTiming(t *testing.T) {
	for _, test := range []struct {
		command byte
		newNote bool
		want    string
	}{
		{0xd0, true, ".+++++"},
		{0xd1, true, ".+++++"},
		{0xd2, true, "..++++"},
		{0xd6, true, "......"},
		{0xd0, false, "++++++"},
		{0xc0, true, "+....."},
		{0xc1, true, "+....."},
		{0xc2, true, "++...."},
		{0xc0, false, "+....."},
		{0xc2, false, "++...."},
	} {
		data := (itWorkload{channels: 1, speed: 6, noteRows: 64}).song()
		row := 0
		if !test.newNote {
			row = 1
		}

		cell := &data.Patterns[0][row].(layout.Row[period.Linear])[0]
		cell.What |= itfile.ChannelDataFlagCommand
		cell.Effect, cell.EffectParameter = 'S'-'@', channel.DataEffect(test.command)
		player, err := machine.NewMachine(data, settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(8000)
		for tick := 0; tick < (row+1)*6; tick++ {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			if tick < row*6 {
				continue
			}

			audible := slices.ContainsFunc(out.Stereo.Frames, func(frame mixing.StereoFrame) bool { return frame != (mixing.StereoFrame{}) })
			if audible != (test.want[tick%6] == '+') {
				t.Fatalf("S%02X new note=%t tick %d: audible=%t, want %s",
					test.command,
					test.newNote,
					tick%6,
					audible,
					test.want)
			}
		}
	}
}

func TestITStreamDecoderFailure(t *testing.T) {
	failure := errors.New("second page failed")
	stream, err := pcm.NewStream(257, 2, pcm.StreamConfig{PageFrames: 128}, func(ctx context.Context, first int, dst []volume.Matrix) error {
		if first != 0 {
			return failure
		}

		for index := range dst {
			dst[index].Channels = 2
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	defer stream.Close()
	if err := stream.Prime(t.Context(), 0); err != nil {
		t.Fatal(err)
	}

	data := (itWorkload{channels: 1, speed: 4, noteRows: 1}).song()
	for _, inst := range data.Instruments {
		inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning]).Sample = stream
	}

	player, err := machine.NewMachine(data, settings.UserSettings{})
	if err != nil {
		t.Fatal(err)
	}

	if err := stream.Prime(t.Context(), 128); !errors.Is(err, failure) {
		t.Fatalf("second page: %v",
			err)
	}

	if err := player.Tick(pullOutput(8000)); !errors.Is(err, failure) || stream.Underruns() != 0 {
		t.Fatalf("tick: %v, misses: %d",
			err,
			stream.Underruns())
	}
}

func TestITStreamTelemetry(t *testing.T) {
	testITStreamTelemetry(t, settings.VoiceBudget{})
}

func TestITStreamVoiceBudget(t *testing.T) {
	testITStreamTelemetry(t, settings.VoiceBudget{
		MaxPhysical:        1,
		ResetAndFadeFrames: 8,
	})
}

func testITStreamTelemetry(t *testing.T, budget settings.VoiceBudget) {
	data := (itWorkload{channels: 2, speed: 4, noteRows: 1}).song()
	resume := make(chan struct{})
	stream, err := pcm.NewStream(257, 2, pcm.StreamConfig{}, func(ctx context.Context, first int, dst []volume.Matrix) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-resume:
		}

		for idx := range dst {
			dst[idx] = volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{0.5, -0.25}}
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	defer stream.Close()
	for _, inst := range data.Instruments {
		inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning]).Sample = stream
	}

	player, err := machine.NewMachine(data, settings.UserSettings{
		VoiceBudget: budget,
	})
	if err != nil {
		t.Fatal(err)
	}

	var stats mixing.Telemetry
	out := sampler.NewSampler(8000, 2, 1, nil)
	out.Stereo = &mixing.StereoMixer{Telemetry: &stats}
	if budget.MaxPhysical > 0 {
		out.Workers = voiceWorkers(t, 2, 4, 160)
	}

	if _, err := stream.ReadFrame(0); err != pcm.ErrUnderrun {
		t.Fatal(err)
	}

	if err := player.Tick(out); err != nil {
		t.Fatal(err)
	}

	if stats.Voices.Physical != 2 || stats.Voices.Virtual != 0 {
		t.Fatalf("both streaming voices must keep reading pages: %+v",
			stats.Voices)
	}

	misses := uint64(2 * len(out.Stereo.Frames))
	if misses == 0 || stats.Underruns != misses || stream.Underruns() != misses+1 || stats.Fallbacks[mixing.FallbackSource] != 2 {
		t.Fatalf("voice misses %d, stream misses %d, fallbacks %v",
			stats.Underruns,
			stream.Underruns(),
			stats.Fallbacks)
	}

	for _, frame := range out.Stereo.Frames {
		if frame != (mixing.StereoFrame{}) {
			t.Fatal("missing samples leaked audio")
		}
	}

	close(resume)
	if err := stream.Prime(t.Context(), 0); err != nil {
		t.Fatal(err)
	}

	if err := player.Tick(out); err != nil {
		t.Fatal(err)
	}

	if stats.WorkerVoices != 0 {
		t.Fatal("stream reads must run on the owner")
	}

	if stats.Underruns != misses || out.Stereo.Frames[0] == (mixing.StereoFrame{}) {
		t.Fatal("playback did not recover cleanly")
	}
}

func TestStatefulSeekSubsongs(t *testing.T) {
	data := itWorkload{channels: 1, speed: 1, noteRows: 1}.song()
	data.Patterns[0] = data.Patterns[0][:4]
	data.OrderList = []index.Pattern{0, index.InvalidPattern, 0, index.NextPattern}
	data.Instruments[0].Static.VolumeVariation, data.Instruments[0].Static.PanVariation = 75, 32
	player, err := machine.NewMachine(data, settings.UserSettings{ITAllSubsongs: true})
	if err != nil {
		t.Fatal(err)
	}

	out := pullOutput(8000)
	var want [][]mixing.StereoFrame
	for range 8 {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		want = append(want, slices.Clone(out.Stereo.Frames))
	}

	seek := player.(machine.SeekControl)
	for _, order := range []index.Order{0, 2} {
		if err := seek.SeekTo(order, 0, 8000, 8); err != nil {
			t.Fatal(err)
		}

		for tick := range 4 {
			if err := player.Tick(out); err != nil || !slices.Equal(out.Stereo.Frames, want[2*int(order)+tick]) {
				t.Error("subsong changed", order, tick, err)
			}
		}
	}

	for _, position := range []machine.Position{{Order: 1}, {Order: 3}, {Row: 4}} {
		if _, err := seek.FramesTo(position.Order, position.Row, 8000, 1); !errors.Is(err, machine.ErrUnreachable) {
			t.Error(position, err)
		}
	}

	data.OrderList = []index.Pattern{index.InvalidPattern, 0}
	var user settings.UserSettings
	user.Start.Order.Set(1)
	player, err = machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	if err := player.(machine.SeekControl).SeekTo(1, 0, 8000, 5); !errors.Is(err, machine.ErrUnreachable) {
		t.Fatal("end marker at playback origin", err)
	}
}

func TestITSubsongVoiceGeneration(t *testing.T) {
	data := itWorkload{channels: 1, speed: 1, noteRows: 1}.song()
	data.Patterns[0] = data.Patterns[0][:1]
	data.OrderList = []index.Pattern{0, index.InvalidPattern, 0}
	player, err := machine.NewMachine(data, settings.UserSettings{ITAllSubsongs: true})
	if err != nil {
		t.Fatal(err)
	}

	controller := player.(machine.VoiceController)
	out := pullOutput(8000)
	if err := player.Tick(out); err != nil {
		t.Fatal(err)
	}

	previous, ok := controller.VoiceAt(0)
	if !ok {
		t.Fatal("missing first subsong voice")
	}

	if err := player.Tick(out); err != nil {
		t.Fatal(err)
	}

	if _, ok := controller.VoiceAt(0); !ok || controller.ApplyVoiceAction(previous, note.ActionCut) {
		t.Fatal("expected a fresh foreground voice at the subsong boundary")
	}
}

func TestITChannelTail(t *testing.T) {
	player := itWorkload{channels: 1, speed: 4, noteRows: 4}.player(t)
	controller := player.(machine.VoiceController)
	stage := filter.WithTail(filter.NewAmigaLPF(8000), 6)
	if err := controller.SetChannelFilter(0, stage.Clone()); err != nil {
		t.Fatal(err)
	}

	out := pullOutput(8000)
	if err := player.Tick(out); err != nil {
		t.Fatal(err)
	}

	handle, ok := controller.VoiceAt(0)
	if !ok || !controller.ApplyVoiceAction(handle, note.ActionCut) {
		t.Fatal("could not cut foreground note")
	}

	if err := controller.SetChannelFilter(0, nil); err != nil {
		t.Fatal(err)
	}

	if !out.Stereo.Drain() || len(out.Stereo.Frames) != 6 || out.Stereo.Frames[0] == (mixing.StereoFrame{}) || out.Stereo.Drain() {
		t.Fatal("expected six low-pass filter tail frames after the cut")
	}
}

func TestITRackGUSClocks(t *testing.T) {
	renderBlock := func(channels int, rack bool) []volume.Volume {
		t.Helper()
		data := (itWorkload{channels: channels, speed: 4, noteRows: 4}).song()
		row := data.Patterns[0][0].(layout.Row[period.Linear])
		clear(row[1:])
		user := settings.UserSettings{Player: settings.PlayerIT214, Platform: settings.PlatformGUS}
		outputs := 2
		if rack {
			outputs = 4
			user.Cards = []settings.Platform{settings.PlatformGUS, settings.PlatformGUS}
			user.CardMap = append(slices.Repeat([]int{1}, 32), slices.Repeat([]int{2}, 16)...)
			data.ChannelSettings[32].InitialPanning = data.ChannelSettings[0].InitialPanning
			row[32] = row[0]
		}

		engine, err := machine.NewMachine(data, user)
		if err != nil {
			t.Fatal(err)
		}

		out := sampler.NewSampler(48000, outputs, 1, nil)
		var samples []volume.Volume
		out.OnSpeakers = func(_ render.RowRender, block []volume.Volume) { samples = append(samples, block...) }
		for range 2 {
			if err := engine.Tick(out); err != nil {
				t.Fatal(err)
			}
		}

		return samples
	}

	front, rear, rack := renderBlock(32, false), renderBlock(16, false), renderBlock(48, true)
	if len(rack) != 2*len(front) || len(front) != len(rear) || slices.Equal(front, rear) {
		t.Fatal("expected two independent GUS rates on a common timeline")
	}

	for index := range front {
		offset := index/2*4 + index%2
		if rack[offset] != front[index] || rack[offset+2] != rear[index] {
			t.Fatalf("GUS clock or sample history mismatch at sample %d",
				index)
		}
	}
}

func TestITRackVoiceBudget(t *testing.T) {
	const channels = 40
	for _, test := range []struct{ first, budget, want int }{{20, 0, 40}, {36, 0, 36}, {36, 34, 34}, {40, 0, 32}} {
		data := (itWorkload{channels: channels, speed: 4, noteRows: 4}).song()
		for _, inst := range data.Instruments {
			inst.Static.VoiceFilter = filter.Info{}
		}

		user := settings.UserSettings{Player: settings.PlayerIT214, Cards: []settings.Platform{settings.PlatformGUS, settings.PlatformGUS}, UseHardwareLimits: true}
		user.VoiceBudget.MaxPhysical = test.budget
		for slot := range channels {
			card := 1
			if slot >= test.first {
				card = 2
			}

			user.CardMap = append(user.CardMap, card)
		}

		player, err := machine.NewMachine(data, user)
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(48000)
		var stats mixing.Telemetry
		out.Stereo.Telemetry = &stats
		for range 2 {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			if stats.Voices.Physical != test.want || stats.Voices.Virtual != channels-test.want {
				t.Fatalf("rack limits %+v: %+v",
					test,
					stats.Voices)
			}
		}
	}
}

func TestITGUSVoiceBudget(t *testing.T) {
	const channels = 40
	work := itWorkload{channels: channels, speed: 4, noteRows: 4}
	for _, test := range []struct {
		limits       bool
		budget, want int
	}{
		{false, 0, channels},
		{true, 0, 32},
		{true, 12, 12},
		{true, 36, 32},
	} {
		user := settings.UserSettings{Player: settings.PlayerIT214, Platform: settings.PlatformGUS, UseHardwareLimits: test.limits}
		user.VoiceBudget.MaxPhysical = test.budget
		data := work.song()
		for _, inst := range data.Instruments {
			inst.Static.VoiceFilter = filter.Info{}
		}

		player, err := machine.NewMachine(data, user)
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(48000)
		var stats mixing.Telemetry
		out.Stereo.Telemetry = &stats
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		if stats.Voices.Physical != test.want || stats.Voices.Virtual != channels-test.want {
			t.Fatalf("GUS limits %+v: %+v",
				test,
				stats.Voices)
		}
	}
}

func TestITVoiceBudget(t *testing.T) {
	const channels = 4
	work := itWorkload{channels: channels, speed: 4, noteRows: 4, envelopes: true}
	for _, limit := range []int{1, 2 * channels} {
		var user settings.UserSettings
		user.Reset()
		user.EnableNewNoteActions = limit > 1
		user.CubicInterpolation = true
		makePlayer := func(user settings.UserSettings) machine.MachineTicker {
			data := work.song()
			for _, inst := range data.Instruments {
				inst.Static.VoiceFilter = filter.Info{}
			}

			player, err := machine.NewMachine(data, user)
			if err != nil {
				t.Fatal(err)
			}

			return player
		}

		baseline := makePlayer(user)
		winner := 0
		user.VoiceBudget = settings.VoiceBudget{
			MaxPhysical: limit,
			HoldTicks:   1,
			Priority: func(slot int) int {
				if slot == winner {
					return 1
				}
				return 0
			},
		}

		player := makePlayer(user)
		ref, out := pullOutput(8000), pullOutput(8000)
		ref.Stereo.DisableBlockVoices = true
		if limit == 1 {
			ref.Stereo.Route = func(slot int, matrix mixing.StereoMatrix) mixing.StereoMatrix {
				if slot == winner {
					return matrix
				}

				return mixing.StereoMatrix{}
			}
		}

		var stats mixing.Telemetry
		out.Stereo.Telemetry = &stats
		peak := 0
		for tick := range 256 {
			winner = tick % channels
			if err := baseline.Tick(ref); err != nil {
				t.Fatal(err)
			}

			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			if !slices.Equal(out.Stereo.Frames, ref.Stereo.Frames) {
				t.Fatalf("limit %d tick %d: promoted audio differs from the always-sampled reference",
					limit,
					tick)
			}

			counts := stats.Voices
			if counts.Physical > limit || counts.Virtual != max(0, channels-limit) {
				t.Fatalf("limit %d tick %d: %+v",
					limit,
					tick,
					counts)
			}

			peak = max(peak, counts.Physical)
		}

		if peak != limit || !errors.Is(player.Tick(out), song.ErrStopSong) || !errors.Is(baseline.Tick(ref), song.ErrStopSong) {
			t.Fatal("did not reach the expected physical count and song end", limit, peak)
		}
	}
}

func BenchmarkITVoiceBudget(b *testing.B) {
	work := itWorkload{channels: 48, speed: 4, noteRows: 4}
	for _, mode := range []struct {
		name  string
		limit int
	}{
		{"Unlimited", 0},
		{"Physical16", 16},
	} {
		b.Run(mode.name, func(b *testing.B) {
			var user settings.UserSettings
			user.Reset()
			user.VoiceBudget.MaxPhysical = mode.limit
			out := pullOutput(48000)
			b.ReportAllocs()
			for b.Loop() {
				b.StopTimer()
				player, err := machine.NewMachine(work.song(), user)
				if err != nil {
					b.Fatal(err)
				}

				b.StartTimer()
				for range 256 {
					if err := player.Tick(out); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}

func voiceWorkers(tb testing.TB, count, voices, frames int) *mixing.VoiceWorkers {
	tb.Helper()
	pool, err := mixing.NewVoiceWorkers(count, voices, frames)
	if err != nil {
		tb.Fatal(err)
	}

	tb.Cleanup(pool.Close)
	return pool
}

func echoSong(split bool) *layout.Song[period.Linear] {
	data := (itWorkload{channels: 2, speed: 1, noteRows: 64}).song()
	data.ChannelPlugins = []uint32{1, 1}
	data.FilterPlugins = make(map[int]filter.Info)
	for slot, delay := range []float32{39.05 / 1999, 59.05 / 1999} {
		data.FilterPlugins[slot] = filter.Info{
			Name: "echo",
			Params: filter.EchoFilterSettings{
				WetDryMix:  1,
				Feedback:   0.5,
				LeftDelay:  delay,
				RightDelay: delay,
				PanDelay:   1,
			},
		}

		data.ChannelSettings[slot].InitialPanning = itPan.FromPan64(0)
		data.Patterns[0][0].(layout.Row[period.Linear])[slot].Note = 60
		data.Patterns[0][1].(layout.Row[period.Linear])[slot] = channel.Data[period.Linear]{What: itfile.ChannelDataFlagNote, Note: 254}
		payload := data.Instruments[slot].Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning])
		payload.Sample = pcm.NewSample([]byte{96, 0, 0, 0}, 4, 1, pcm.SampleDataFormat8BitSigned)
		payload.Loop = &loop.Disabled{}
	}

	if split {
		data.Instruments[1].Static.PluginSlot = 2
	}

	return data
}

func TestITReverbSend(t *testing.T) {
	render := func(global bool, left, right channel.DataEffect, plugin uint32) []mixing.StereoFrame {
		t.Helper()
		data := echoSong(false)
		data.ChannelPlugins = []uint32{plugin, 0}
		data.ChannelSettings[1].InitialPanning = itPan.FromPan64(64)
		for slot, command := range []channel.DataEffect{left, right} {
			if command != 0 {
				cell := &data.Patterns[0][0].(layout.Row[period.Linear])[slot]
				cell.What |= itfile.ChannelDataFlagCommand
				cell.Effect, cell.EffectParameter = 'S'-'@', command
			}

			cut := &data.Patterns[0][1].(layout.Row[period.Linear])[slot]
			cut.What |= itfile.ChannelDataFlagCommand
			cut.Effect, cut.EffectParameter = 'S'-'@', 0x98
		}

		player, err := machine.NewMachine(data, settings.UserSettings{SongReverb: global})
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(8000)
		out.StereoSeparation = 1
		var frames []mixing.StereoFrame
		for range 3 {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			frames = append(frames, out.Stereo.Frames...)
		}

		return frames
	}

	dry := render(false, 0, 0, 0)
	left := render(false, 0x99, 0, 0)
	right := render(true, 0x98, 0, 0)
	plugin := render(false, 0x99, 0, 1)
	const step = 16.0 / (1 << 27)
	if left[0][0] >= dry[0][0] || math.Abs(float64(left[0][1]-dry[0][1])) > step || right[0][1] >= dry[0][1] || math.Abs(float64(right[0][0]-dry[0][0])) > step {
		t.Fatalf("dry %v left %v right %v",
			dry[0],
			left[0],
			right[0])
	}

	if left[96][0] <= 0 || right[96][1] <= 0 || left[165][1] == 0 || right[165][0] == 0 || plugin[96][0] != 0 || plugin[320][1] <= 0 {
		t.Fatalf("first %v/%v, disabled %v/%v, plugin %v/%v",
			left[96],
			right[96],
			left[165],
			right[165],
			plugin[96],
			plugin[320])
	}
}

func TestITEchoSamplePreAmp(t *testing.T) {
	render := func(mix song.SampleMix, mute bool) float64 {
		t.Helper()
		data := echoSong(false)
		data.SampleMix = &mix
		data.GlobalVolume = 64
		player, err := machine.NewMachine(data, settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(8000)
		out.StereoSeparation = 1
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		if mute {
			control := player.(interface {
				SetGlobalVolume(itVolume.FineVolume) error
			})
			if err := control.SetGlobalVolume(0); err != nil {
				t.Fatal(err)
			}
		}

		for range 2 {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}
		}

		return float64(out.Stereo.Frames[0][1])
	}

	full := render(song.SampleMix{PreAmp: 1}, false)
	legacy := render(song.SampleMix{PreAmp: 0.5, GlobalVolumeOnSamples: true}, true)
	master := render(song.SampleMix{PreAmp: 0.5}, true)
	if full <= 0 || math.Abs(legacy-full/2) > 1e-6 || master != 0 {
		t.Fatalf("delayed return: full %v, half preamp before mute %v, muted master %v",
			full,
			legacy,
			master)
	}
}

func TestITEchoMaster(t *testing.T) {
	render := func(premix bool, flags uint8, target uint32, channels []uint32) []byte {
		t.Helper()
		data := echoSong(false)
		data.ChannelPlugins = channels
		info := data.FilterPlugins[0]
		info.Slot = filter.SlotMix{Flags: flags, Output: target}
		data.FilterPlugins[0] = info
		player, err := machine.NewMachine(data, settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(8000)
		var pcmBytes []byte
		if premix {
			out.Stereo = nil
			out.ReusePremix = true
			out.OnGenerate = func(block *output.PremixData) {
				pcmBytes = append(pcmBytes, out.Mixer().Flatten(block.SamplesLen, block.Data, block.MixerVolume, sampling.Format16BitLESigned)...)
			}
		}

		for range 8 {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			if !premix {
				pcmBytes = out.Stereo.AppendPCM16LE(pcmBytes)
			}
		}

		return pcmBytes
	}

	for _, target := range []uint32{0, 0x81} {
		for _, flags := range []uint8{0, 2} {
			control := render(false, flags, target, []uint32{1, 1})
			if !slices.ContainsFunc(control, func(value byte) bool { return value != 0 }) {
				t.Fatal("silent Echo control")
			}

			for _, premix := range []bool{false, true} {
				for _, channels := range [][]uint32{nil, {1, 0}, {1, 1}} {
					if got := render(premix, flags|1, target, channels); !slices.Equal(got, control) {
						t.Fatalf("master Echo differs: premix=%t flags=%d output=%x channels=%v",
							premix,
							flags,
							target,
							channels)
					}
				}
			}
		}
	}
}

func TestITEchoSlotMix(t *testing.T) {
	impulse := func(slot filter.SlotMix) []mixing.StereoFrame {
		t.Helper()
		data := echoSong(false)
		info := data.FilterPlugins[0]
		info.Slot = slot
		data.FilterPlugins[0] = info
		player, err := machine.NewMachine(data, settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(8000)
		out.StereoSeparation = 1
		var frames []mixing.StereoFrame
		for range 6 {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			frames = append(frames, out.Stereo.Frames[0])
		}

		return frames
	}

	plain := impulse(filter.SlotMix{Flags: 2, Gain: 20})
	full := impulse(filter.SlotMix{})
	blend := impulse(filter.SlotMix{Gain: 20, DryRatio: 0.25})
	chain := impulse(filter.SlotMix{Output: 0x81})
	sub := impulse(filter.SlotMix{Mode: 1})
	feedbackGain := volume.Volume(math.Sqrt(0.75))
	if plain[0][0] <= 0 || plain[2][1] != 0 || full[0][0] != 0 || full[2][1] != plain[0][0]*feedbackGain || blend[0][0] != plain[0][0]/2 || blend[2][1] != full[2][1]*1.5 || sub[0][0] != plain[0][0] || sub[2][1] != -full[2][1] {
		t.Fatalf("bypass %v full %v blend %v subtract %v",
			plain,
			full,
			blend,
			sub)
	}

	if chain[0][0] != 0 || chain[2][1] != 0 || chain[3][1] != 0 || chain[5][0] != full[2][1]*feedbackGain {
		t.Fatalf("incorrect chain %v",
			chain)
	}
}

func TestITSharedModulatedDelay(t *testing.T) {
	for _, modern := range []bool{true, false} {
		data := echoSong(false)
		saved := &filter.SavedPlugin{PluginID: filter.PluginID{Type: [4]byte{'O', 'M', 'X', 'D'}, Unique: [4]byte{0x92, 0x3d, 0xca, 0xef}}, Data: make([]byte, 32)}
		if !modern {
			saved.Version = 0x01290000
		}

		data.FilterPlugins[0] = filter.Info{Saved: saved}
		player, err := machine.NewMachine(data, settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		control := player.(machine.PluginControl)
		if !control.SetPluginParameter(1, 0, 1) || !control.SetPluginParameter(1, 5, 0.5) {
			t.Fatal("missing Flanger slot")
		}

		out := pullOutput(8000)
		out.StereoSeparation = 1
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		frame := out.Stereo.Frames[2]
		if frame[0] <= 0 || (math.Abs(float64(frame[1])) < 1e-6) != modern {
			t.Fatalf("modern=%t: zero-delay return %v",
				modern,
				frame)
		}
	}
}

type hostedInstrument struct {
	events         [][3]byte
	opened, closed int
	level          float32
}

func (host *hostedInstrument) ResolveVST2(identity plugin.VST2Identity) (func() (plugin.VST2Instance, error), bool) {
	return func() (plugin.VST2Instance, error) {
		host.opened++
		return host, nil
	}, identity.Shell == 17
}

func (host *hostedInstrument) Info() plugin.VST2Info {
	return plugin.VST2Info{Outputs: 1, Instrument: true}
}

func (host *hostedInstrument) SetChunk([]byte, bool) error     { return nil }
func (host *hostedInstrument) SetProgram(int) error            { return nil }
func (host *hostedInstrument) SetParameter(int, float32) error { return nil }

func (host *hostedInstrument) Close() error {
	host.closed++
	return nil
}

func (host *hostedInstrument) Events(messages [][3]byte) error {
	host.events = append(host.events, messages...)
	for _, event := range messages {
		switch event[0] & 0xf0 {
		case 0x90:
			host.level = 0.5 * float32(event[2]) / 127
		case 0x80:
			host.level = 0
		}
	}

	return nil
}

func (host *hostedInstrument) Process(inputs, outputs [][]float32, frames, rate int, send func([3]byte)) error {
	for frame := range frames {
		outputs[0][frame] = host.level
	}

	return nil
}

type seekRecorder struct {
	slot      uint32
	silent    bool
	instances []*seekRecorder
	values    []float32
	messages  [][3]byte
	blocks    int
	transport []plugin.Transport
}

func (host *seekRecorder) SetTransport(position plugin.Transport) {
	host.transport = append(host.transport, position)
}

func (host *seekRecorder) OpenSlot(number uint32, _ *filter.SavedPlugin, _ *filter.SlotMix) (plugin.Processor, bool, error) {
	if number != max(1, host.slot) {
		return nil, false, nil
	}

	processor := &seekRecorder{silent: host.silent}
	host.instances = append(host.instances, processor)
	return processor, true, nil
}

func (host *seekRecorder) PendingFrames() int { return 0 }

func (host *seekRecorder) Process(input, output []mixing.StereoFrame, _ plugin.Context) {
	host.blocks++
	if host.silent {
		clear(output)
		return
	}

	copy(output, input)
}

func (host *seekRecorder) SendMIDI(message [3]byte) {
	host.messages = append(host.messages, message)
}

func (host *seekRecorder) SetParameter(parameter int, value float32) bool {
	if parameter != 2 {
		return false
	}

	host.values = append(host.values, value)
	return true
}

type seekVST struct {
	hostedInstrument
	replacement *seekVST
	fail        bool
}

func (host *seekVST) ResolveVST2(plugin.VST2Identity) (func() (plugin.VST2Instance, error), bool) {
	return func() (plugin.VST2Instance, error) {
		if host.opened == 0 {
			host.opened++
			return host, nil
		}

		host.replacement = &seekVST{fail: true}
		return host.replacement, nil
	}, true
}

func (host *seekVST) Info() plugin.VST2Info {
	return plugin.VST2Info{Inputs: 2, Outputs: 2, Parameters: 1}
}

func (host *seekVST) SetParameter(int, float32) error {
	if host.fail {
		return errors.New("parameter restoration failed")
	}

	return nil
}

func TestStatefulSeekVSTFailure(t *testing.T) {
	data := trackerSequence("it", []sequenceCell{{inst: 1, command: 26, param: 42}, {}}).(*layout.Song[period.Linear])
	saved := &filter.SavedPlugin{}
	copy(saved.Type[:], "PtsV")
	data.FilterPlugins = map[int]filter.Info{0: {Saved: saved}}
	data.ChannelPlugins = []uint32{1}
	var table filter.MacroTable
	copy(table.Parameterized[0][:], "F0F080z")
	data.ChannelSettings[0].Memory.Shared.Macros = &table
	var host seekVST
	player, err := machine.NewMachine(data, settings.UserSettings{VST2Host: &host})
	if err != nil {
		t.Fatal(err)
	}

	if err := player.(machine.SeekControl).SeekTo(0, 1, 8000, 6); err == nil || host.closed != 0 || host.replacement == nil || host.replacement.closed != 1 {
		t.Fatal("expected failure with original VST still open", err, host.closed, host.replacement)
	}

	if !player.(machine.PluginControl).SetPluginParameter(1, 0, 0.5) {
		t.Fatal("original processor is not usable after rollback")
	}
}

func TestStatefulSeekRandomVibrato(t *testing.T) {
	for _, sample := range []bool{false, true} {
		t.Run(fmt.Sprintf("sample=%t", sample), func(t *testing.T) {
			checkSeekVibrato(t, sample)
		})
	}
}

func checkSeekVibrato(t *testing.T, sample bool) {
	data := trackerSequence("it", []sequenceCell{{inst: 1, command: 19, param: 0x33}, {command: 8, param: 0x4f}, {command: 8, param: 0x4f}}).(*layout.Song[period.Linear])
	if sample {
		data = trackerSequence("it", []sequenceCell{{inst: 1}, {}, {inst: 1}}).(*layout.Song[period.Linear])
		vibrato := &data.Instruments[0].Static.AutoVibrato
		vibrato.Enabled, vibrato.PC, vibrato.WaveformSelection = true, data.Instruments[0].Static.PC, 3
		vibrato.Rate, vibrato.Depth, vibrato.Sweep = 5, 32, 255
	}

	player, err := machine.NewMachine(data, settings.UserSettings{})
	if err != nil {
		t.Fatal(err)
	}

	out := pullOutput(8000)
	var want [][]mixing.StereoFrame
	for tick := range 18 {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		if tick >= 12 {
			want = append(want, slices.Clone(out.Stereo.Frames))
		}
	}

	if err := player.(machine.SeekControl).SeekTo(0, 2, 8000, 12); err != nil {
		t.Fatal(err)
	}

	for number, expected := range want {
		if err := player.Tick(out); err != nil || !slices.Equal(out.Stereo.Frames, expected) {
			t.Fatal("random vibrato changed", number, err)
		}
	}
}

func TestStatefulSeekRandomLFO(t *testing.T) {
	for _, wave := range []byte{4, 5} {
		data := trackerSequence("it", []sequenceCell{{inst: 1}, {}, {}}).(*layout.Song[period.Linear])
		saved := &filter.SavedPlugin{Data: make([]byte, 33)}
		copy(saved.Type[:], "OMPT")
		copy(saved.Unique[:], "LFO ")
		copy(saved.Data, "LFO ")
		for index, value := range []float32{0.5, 0.5, 1} {
			binary.LittleEndian.PutUint32(saved.Data[8+4*index:], math.Float32bits(value))
		}

		saved.Data[20], saved.Data[24] = wave, 2
		data.FilterPlugins = map[int]filter.Info{0: {Saved: saved, Slot: filter.SlotMix{Output: 0x81}}, 1: {Saved: &filter.SavedPlugin{}}}
		data.ChannelPlugins = []uint32{1}
		host := seekRecorder{slot: 2}
		player, err := machine.NewMachine(data, settings.UserSettings{SlotHost: &host})
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(8000)
		seek := player.(machine.SeekControl)
		for tick := range 18 {
			if tick == 12 {
				if _, err := seek.FramesTo(0, 2, 8000, 12); err != nil {
					t.Fatal(err)
				}
			}

			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}
		}

		if err := seek.SeekTo(0, 2, 8000, 12); err != nil {
			t.Fatal(err)
		}

		for range 6 {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}
		}

		want, got := host.instances[0].values, host.instances[1].values
		if len(want) != 18 || !slices.Equal(got, want[11:]) {
			t.Errorf("LFO wave %d: live %v, seek %v",
				wave,
				want,
				got)
		}
	}
}

func TestStatefulSeekVoices(t *testing.T) {
	data := trackerSequence("it", []sequenceCell{{inst: 1}, {}, {inst: 1}, {inst: 1}, {inst: 1}}).(*layout.Song[period.Linear])
	data.InitialTempo = 1
	data.Instruments[0].Static.VolumeVariation, data.Instruments[0].Static.PanVariation = 80, 48
	player, err := machine.NewMachine(data, settings.UserSettings{})
	if err != nil {
		t.Fatal(err)
	}

	seek, voices := player.(machine.SeekControl), player.(machine.VoiceController)
	out := pullOutput(8000)
	tick := func() []mixing.StereoFrame {
		t.Helper()
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		return slices.Clone(out.Stereo.Frames)
	}

	tick()
	first, ok := voices.VoiceAt(0)
	if !ok {
		t.Fatal("missing foreground voice")
	}

	want := [][]mixing.StereoFrame{tick(), tick(), tick(), tick()}
	for range 2 {
		if err := seek.SeekTo(0, 1, 8000, 1); err != nil {
			t.Fatal(err)
		}

		for number, expected := range want {
			if !slices.Equal(tick(), expected) {
				t.Errorf("instrument swing changed on row %d", number+1)
			}
		}
	}

	if err := seek.SeekTo(0, 1, 8000, 1); err != nil {
		t.Fatal(err)
	}

	if voices.ApplyVoiceAction(first, note.ActionCut) {
		t.Fatal("stale handle cut a reconstructed note")
	}
}

func TestStatefulSeekTransport(t *testing.T) {
	data := trackerSequence("it", []sequenceCell{{inst: 1}, {}, {}})
	var observer seekRecorder
	user := settings.UserSettings{Transport: settings.TransportSettings{Observer: &observer}}
	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	seek := player.(machine.SeekControl)
	if err := seek.SeekTo(0, 1, 8000, 6); err != nil || len(observer.transport) != 0 {
		t.Fatal(err, observer.transport)
	}

	if err := player.Tick(pullOutput(8000)); err != nil {
		t.Fatal(err)
	}

	if len(observer.transport) != 1 || observer.transport[0].Frame != 960 || observer.transport[0].Transition != plugin.Seek {
		t.Fatal(observer.transport)
	}

	boundary := trackerSequence("it", []sequenceCell{{inst: 1}, {}, {}}).(*layout.Song[period.Linear])
	boundary.OrderList = []index.Pattern{0, 0}
	boundary.Patterns[0] = boundary.Patterns[0][:3]
	player, err = machine.NewMachine(boundary, user)
	if err != nil {
		t.Fatal(err)
	}

	if err := player.(machine.SeekControl).SeekTo(1, 0, 8000, 18); err != nil {
		t.Fatal(err)
	}

	if err := player.Tick(pullOutput(8000)); err != nil {
		t.Fatal(err)
	}

	if current := observer.transport[len(observer.transport)-1]; current.PPQ != 4 || current.Bar != 4 || current.Transition != plugin.Seek {
		t.Fatal(current)
	}
}

func TestStatefulSeekCard(t *testing.T) {
	data := trackerSequence("it", []sequenceCell{{inst: 1}, {}}).(*layout.Song[period.Linear])
	data.ChannelPlugins = []uint32{1}
	var host seekRecorder
	user := settings.UserSettings{
		Cards: []settings.Platform{settings.PlatformSB16},
		ConfigureCard: func(card *settings.UserSettings) {
			card.SlotHost = &host
			card.Transport.Observer = &host
		},
	}

	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	seek := player.(machine.SeekControl)
	if _, err := seek.FramesTo(0, 1, 8000, 6); err != nil || len(host.instances) != 1 || len(host.transport) != 0 {
		t.Fatal("card reconnected live endpoints", err, len(host.instances), host.transport)
	}

	if err := seek.SeekTo(0, 1, 8000, 6); err != nil || len(host.instances) != 2 || len(host.transport) != 0 {
		t.Fatal("card pre-roll was not isolated", err, len(host.instances), host.transport)
	}
}

func TestITMutedDryRatio(t *testing.T) {
	data := trackerSequence("it", []sequenceCell{{}, {command: 26, param: 0}, {inst: 1}}).(*layout.Song[period.Linear])
	data.InitialTempo = 1
	data.ChannelPlugins = []uint32{1}
	var table filter.MacroTable
	copy(table.Parameterized[0][:], "F0F003z")
	data.ChannelSettings[0].Memory.Shared.Macros = &table
	host := seekRecorder{silent: true}
	player, err := machine.NewMachine(data, settings.UserSettings{SlotHost: &host})
	if err != nil {
		t.Fatal(err)
	}

	control := player.(interface {
		SetChannelMute(index.Channel, bool) error
	})
	out := pullOutput(8000)
	for row, muted := range []bool{false, true, false} {
		if err := control.SetChannelMute(0, muted); err != nil {
			t.Fatal(err)
		}

		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		audible := slices.ContainsFunc(out.Stereo.Frames, func(pair mixing.StereoFrame) bool { return pair != (mixing.StereoFrame{}) })
		if audible != (row == 2) {
			t.Fatal("dry ratio did not follow the muted macro", row, audible)
		}
	}
}

func TestStatefulSeekDryRatio(t *testing.T) {
	data := trackerSequence("it", []sequenceCell{
		{inst: 1}, {command: 26, param: 0}, {command: 26, param: 63}, {}, {command: 26, param: 127}, {},
	}).(*layout.Song[period.Linear])
	data.InitialTempo = 1
	data.ChannelPlugins = []uint32{1}
	var table filter.MacroTable
	copy(table.Parameterized[0][:], "F0F003zF0F082zB007z")
	data.ChannelSettings[0].Memory.Shared.Macros = &table
	host := seekRecorder{silent: true}
	player, err := machine.NewMachine(data, settings.UserSettings{SlotHost: &host})
	if err != nil {
		t.Fatal(err)
	}

	const rate = 8000
	out := pullOutput(rate)
	render := func() []mixing.StereoFrame {
		t.Helper()
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		return slices.Clone(out.Stereo.Frames)
	}

	initial := render()
	render()
	render()
	want := render()
	if slices.Equal(initial, want) {
		t.Fatal("dry return did not expose the source")
	}

	seek := player.(machine.SeekControl)
	if _, err := seek.FramesTo(0, 5, rate, 5); err != nil || len(host.instances) != 1 || len(host.instances[0].messages) != 2 {
		t.Fatal("length query touched live host", err)
	}

	if err := seek.SeekTo(0, 0, rate, 1); err != nil || !slices.Equal(render(), initial) {
		t.Fatal("rewind retained later dry ratio", err)
	}

	if err := seek.SeekTo(0, 3, rate, 3); err != nil || !slices.Equal(render(), want) {
		t.Fatal("seek did not restore latest dry ratio", err)
	}

	restored := host.instances[2]
	if len(restored.messages) != 0 || !slices.Equal(restored.values, []float32{63.0 / 127}) {
		t.Fatal("unexpected restored automation", restored)
	}
}

func TestStatefulSeekAutomation(t *testing.T) {
	data := trackerSequence("it", []sequenceCell{
		{inst: 1, command: 26, param: 10}, {command: 28, param: 40}, {command: 26, param: 70}, {},
	}).(*layout.Song[period.Linear])
	data.InitialTempo = 3
	data.ChannelPlugins = []uint32{1}
	var table filter.MacroTable
	copy(table.Parameterized[0][:], "F0F082zB007z")
	data.ChannelSettings[0].Memory.Shared.Macros = &table
	var host seekRecorder
	player, err := machine.NewMachine(data, settings.UserSettings{SlotHost: &host})
	if err != nil {
		t.Fatal(err)
	}

	const rate = 8000
	out := pullOutput(rate)
	for range 6 {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}
	}

	live := host.instances[0]
	if !slices.Equal(live.values, []float32{10.0 / 127, 20.0 / 127, 30.0 / 127, 40.0 / 127}) || len(live.messages) != 4 {
		t.Fatal(live.values, live.messages)
	}

	seek := player.(machine.SeekControl)
	if frames, err := seek.FramesTo(0, 2, rate, 6); err != nil || frames != 960 {
		t.Fatal(frames, err)
	}

	if len(host.instances) != 1 || len(live.values) != 4 || len(live.messages) != 4 || live.blocks != 6 {
		t.Fatal("query touched the live host", live)
	}

	if err := seek.SeekTo(0, 2, rate, 6); err != nil {
		t.Fatal(err)
	}

	if len(host.instances) != 2 {
		t.Fatal("expected one fresh processor")
	}

	restored := host.instances[1]
	if !slices.Equal(restored.values, []float32{40.0 / 127}) || len(restored.messages) != 0 || restored.blocks != 0 {
		t.Fatal("replayed historical events", restored)
	}

	for range 3 {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}
	}

	if !slices.Equal(restored.values, []float32{40.0 / 127, 70.0 / 127}) || !slices.Equal(restored.messages, [][3]byte{{0xb0, 7, 70}}) {
		t.Fatal("target must execute once", restored)
	}
}

type hostedMIDISlot struct {
	hostedInstrument
	messages []plugin.MIDIEvent
}

func (slot *hostedMIDISlot) MIDIEvents(events []plugin.MIDIEvent) error {
	for _, event := range events {
		event.SysEx = slices.Clone(event.SysEx)
		slot.messages = append(slot.messages, event)
	}

	return nil
}

func (slot *hostedMIDISlot) ProcessMIDI(inputs, outputs [][]float32, frames, rate int, send func(plugin.MIDIEvent)) error {
	for _, message := range slot.messages {
		if message.SysEx != nil {
			send(message)
		}
	}

	return nil
}

type hostedMIDIRack [2]hostedMIDISlot

func (rack *hostedMIDIRack) ResolveVST2(id plugin.VST2Identity) (func() (plugin.VST2Instance, error), bool) {
	return func() (plugin.VST2Instance, error) {
		return &rack[id.Shell], nil
	}, id.Shell < 2
}

func TestITHostedSysEx(t *testing.T) {
	for _, channelFirst := range []bool{false, true} {
		data := echoSong(false)
		data.ChannelPlugins = nil
		if channelFirst {
			data.ChannelPlugins = []uint32{1}
		}

		for number := range 2 {
			saved := &filter.SavedPlugin{Shell: uint32(number)}
			copy(saved.Type[:], "PtsV")
			data.FilterPlugins[number] = filter.Info{Saved: saved, Slot: filter.SlotMix{Output: 0x81}}
		}

		data.Instruments[0].Inst = instrument.Plugin{MIDIChannel: 3}
		data.Instruments[0].Static.PluginSlot = 2
		data.Instruments[0].Static.MIDIProgram = 7
		data.Instruments[0].Static.MIDIBank = 132
		table := &channel.MacroTable{}
		copy(table.Parameterized[0][:], "Bc01zF07D0cpabhz")
		data.ChannelSettings[0].Memory.Shared.Macros = table
		row := data.Patterns[0][0].(layout.Row[period.Linear])
		row[1] = channel.Data[period.Linear]{}
		row[0].What |= itfile.ChannelDataFlagCommand
		row[0].Effect, row[0].EffectParameter = 'Z'-'@', 37
		var rack hostedMIDIRack
		player, err := machine.NewMachine(data, settings.UserSettings{VST2Host: &rack})
		if err != nil {
			t.Fatal(err)
		}

		if err := player.Tick(pullOutput(8000)); err != nil {
			t.Fatal(err)
		}

		if err := player.(interface{ Close() error }).Close(); err != nil {
			t.Fatal(err)
		}

		first, second := rack[0].messages, rack[1].messages
		want := []byte{0xf0, 0x7d, 2, 6, 1, 3, 0, 37, 0xf7}
		if channelFirst {
			if len(first) != 2 || first[0].Short != [3]byte{0xb2, 1, 37} || !slices.Equal(first[1].SysEx, want) || len(second) != 2 {
				t.Fatalf("channel route: %v, %v",
					first,
					second)
			}
		} else if len(first) != 0 || len(second) != 3 {
			t.Fatalf("instrument route: %v, %v",
				first,
				second)
		}

		if second[0].Short[0] != 0x92 || !slices.Equal(second[len(second)-1].SysEx, want) {
			t.Fatalf("instrument note or SysEx lost: %v",
				second)
		}
	}
}

type hostedMIDIDevice struct {
	hostedMIDIRack
	approved bool
	opened   int
	closed   int
	output   []plugin.MIDIEvent
}

func (device *hostedMIDIDevice) ResolveMIDI(config plugin.MIDIConfig) (func() (plugin.MIDIEndpoint, error), bool) {
	return func() (plugin.MIDIEndpoint, error) {
		device.opened++
		return device, nil
	}, device.approved && config.Output.ID == 4
}

func (device *hostedMIDIDevice) ProcessMIDI(events []plugin.MIDIEvent, frames, rate int, send func(plugin.MIDIEvent)) error {
	for _, event := range events {
		event.SysEx = slices.Clone(event.SysEx)
		device.output = append(device.output, event)
	}

	send(plugin.MIDIEvent{SysEx: []byte{0xf0, 0x7d, 42, 0xf7}})
	return nil
}

func (device *hostedMIDIDevice) Close() error {
	device.closed++
	return nil
}

func TestITMIDIDeviceSysEx(t *testing.T) {
	for _, approved := range []bool{false, true} {
		data := echoSong(false)
		device := &filter.SavedPlugin{Data: []byte("fEvN")}
		copy(device.Type[:], "PtsV")
		copy(device.Unique[:], "DIMM")
		const parameter = "F07Dh0cz"
		for _, value := range []uint32{2, 1, 0, 2, 0, 4, 0, 0x24, 1, uint32(len(parameter))} {
			device.Data = binary.LittleEndian.AppendUint32(device.Data, value)
		}

		device.Data = append(device.Data, parameter...)
		receiver := &filter.SavedPlugin{Shell: 1}
		copy(receiver.Type[:], "PtsV")
		data.FilterPlugins[0] = filter.Info{Saved: device, Slot: filter.SlotMix{Output: 0x81}}
		data.FilterPlugins[1] = filter.Info{Saved: receiver}
		data.Instruments[1].Static.MIDIChannel = 5
		table := &channel.MacroTable{}
		copy(table.Parameterized[0][:], "F0F081zF07D00zF7")
		data.ChannelSettings[1].Memory.Shared.Macros = table
		cell := &data.Patterns[0][0].(layout.Row[period.Linear])[1]
		cell.What |= itfile.ChannelDataFlagCommand
		cell.Effect, cell.EffectParameter = 'Z'-'@', 55
		host := &hostedMIDIDevice{approved: approved}
		var missing []filter.PluginID
		player, err := machine.NewMachine(data, settings.UserSettings{VST2Host: host, MissingPlugin: func(id filter.PluginID) { missing = append(missing, id) }})
		if err != nil {
			t.Fatal(err)
		}

		if err := player.Tick(pullOutput(8000)); err != nil {
			t.Fatal(err)
		}

		closer := player.(interface{ Close() error })
		closer.Close()
		closer.Close()
		input := host.hostedMIDIRack[1].messages
		if !approved {
			if len(missing) != 1 || missing[0] != device.PluginID || host.opened != 0 || host.closed != 0 || len(input)+len(host.output) != 0 {
				t.Fatal("unapproved MIDI device was not isolated")
			}

			continue
		}

		if len(missing) != 0 || host.opened != 1 || host.closed != 1 || len(host.output) != 2 || !slices.Equal(host.output[0].SysEx, []byte{0xf0, 0x7d, 1, 4, 55, 0xf7}) || !slices.Equal(host.output[1].SysEx, []byte{0xf0, 0x7d, 0, 55, 0xf7}) {
			t.Fatalf("unexpected device output: %v, missing %v",
				host.output,
				missing)
		}

		if len(input) != 1 || !slices.Equal(input[0].SysEx, []byte{0xf0, 0x7d, 42, 0xf7}) {
			t.Fatalf("unexpected device input: %v",
				input)
		}
	}
}

func TestITSmoothSysEx(t *testing.T) {
	data := (itWorkload{channels: 1, speed: 3, noteRows: 64}).song()
	data.ChannelPlugins = []uint32{1}
	saved := &filter.SavedPlugin{}
	copy(saved.Type[:], "PtsV")
	data.FilterPlugins = map[int]filter.Info{0: {Saved: saved}}
	table := &channel.MacroTable{}
	copy(table.Parameterized[0][:], "F04110421201zzs")
	data.ChannelSettings[0].Memory.Shared.Macros = table
	for index, command := range []channel.Command{'Z' - '@', 28, 28} {
		cell := &data.Patterns[0][index].(layout.Row[period.Linear])[0]
		cell.What |= itfile.ChannelDataFlagCommand
		cell.Effect, cell.EffectParameter = command, []channel.DataEffect{0, 100, 0}[index]
	}

	var rack hostedMIDIRack
	player, err := machine.NewMachine(data, settings.UserSettings{VST2Host: &rack})
	if err != nil {
		t.Fatal(err)
	}

	defer player.(interface{ Close() error }).Close()
	out := pullOutput(8000)
	for range 9 {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}
	}

	values := []byte{0, 33, 66, 100, 66, 33, 0}
	checksums := []byte{127, 61, 123, 55, 123, 61, 127}
	if len(rack[0].messages) != len(values) {
		t.Fatalf("expected one Zxx and six smooth events, got %v",
			rack[0].messages)
	}

	for index, param := range values {
		want := []byte{0xf0, 0x41, 0x10, 0x42, 0x12, 1, param, param, checksums[index], 0xf7}
		if !slices.Equal(rack[0].messages[index].SysEx, want) {
			t.Fatalf("event %d: %x, want %x",
				index,
				rack[0].messages[index].SysEx,
				want)
		}
	}
}

func TestITHostedInstrument(t *testing.T) {
	data := echoSong(false)
	saved := &filter.SavedPlugin{Shell: 17}
	copy(saved.Type[:], "PtsV")
	data.FilterPlugins = map[int]filter.Info{0: {Saved: saved}}
	data.Instruments[0].Inst = instrument.Plugin{MIDIChannel: 3}
	data.Instruments[0].Static.PluginSlot = 1
	data.InstrumentNoteMap = map[uint8]layout.SemitoneSamples{1: {60: layout.NewSemitoneSample(0, 72)}}
	data.Patterns[0][0].(layout.Row[period.Linear])[1] = channel.Data[period.Linear]{}
	data.Patterns[0][1].(layout.Row[period.Linear])[0] = channel.Data[period.Linear]{}
	data.Patterns[0][2].(layout.Row[period.Linear])[0] = channel.Data[period.Linear]{What: itfile.ChannelDataFlagNote, Note: 255}

	host := &hostedInstrument{}
	player, err := machine.NewMachine(data, settings.UserSettings{VST2Host: host})
	if err != nil {
		t.Fatal(err)
	}

	out := pullOutput(8000)
	for tick := range 3 {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		if (out.Stereo.Frames[0][0] > 0) != (tick < 2) {
			t.Fatalf("tick %d: %v events %v",
				tick,
				out.Stereo.Frames[0],
				host.events)
		}
	}

	closer := player.(interface{ Close() error })
	closer.Close()
	closer.Close()
	want := [][3]byte{{0x92, 72, 32}, {0x82, 72, 0}}
	if !slices.Equal(host.events, want) {
		t.Fatalf("expected a held remapped note and release: got %x, want %x",
			host.events,
			want)
	}

	if host.opened != 1 || host.closed != 1 {
		t.Fatalf("host %+v",
			host)
	}
}

func TestITPluginFinetune(t *testing.T) {
	data := trackerSequence("it", []sequenceCell{
		{inst: 1, command: 0x1e}, {command: 0x1f, param: 0xff}, {command: 0x1b, param: 0xff},
		{inst: 1}, {command: 0x1e, param: 0x80}, {},
	}).(*layout.Song[period.Linear])
	data.InitialTempo = 3
	data.Instruments[0].Inst = instrument.Plugin{MIDIChannel: 3}
	data.Instruments[0].Static.PluginSlot = 1
	var host seekRecorder
	player, err := machine.NewMachine(data, settings.UserSettings{SlotHost: &host})
	if err != nil {
		t.Fatal(err)
	}

	out := pullOutput(8000)
	for range 15 {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}
	}

	var bends [][3]byte
	var notes int
	for _, message := range host.instances[0].messages {
		switch message[0] & 0xf0 {
		case 0xe0:
			bends = append(bends, message)

		case 0x90:
			notes++
			if notes == 2 && (len(bends) != 5 || bends[4] != [3]byte{0xe2, 0, 64}) {
				t.Fatal("new note inherited the pitch bend", bends)
			}
		}
	}

	want := [][3]byte{{0xe2, 0, 0}, {0xe2, 85, 42}, {0xe2, 42, 85}, {0xe2, 127, 127}, {0xe2, 0, 64}, {0xe2, 0, 64}}
	if notes != 2 || !slices.Equal(bends, want) {
		t.Fatal("unexpected plugin microtuning", host.instances[0].messages)
	}
}

func TestITHostedVelocity(t *testing.T) {
	for _, override := range []bool{false, true} {
		data := echoSong(false)
		saved := &filter.SavedPlugin{Shell: 17}
		copy(saved.Type[:], "PtsV")
		data.FilterPlugins = map[int]filter.Info{0: {Saved: saved}}
		data.Patterns[0][0].(layout.Row[period.Linear])[1] = channel.Data[period.Linear]{}

		host := &hostedInstrument{}
		us := settings.UserSettings{VST2Host: host}
		if override {
			us.InstrumentRoutes = map[int]uint32{1: 1}
		} else {
			data.Instruments[0].Inst = instrument.Plugin{MIDIChannel: 1}
			data.Instruments[0].Static.PluginSlot = 1
		}

		const withVolume = itfile.ChannelDataFlagNote | itfile.ChannelDataFlagVolPan
		for row, cell := range []channel.Data[period.Linear]{
			{What: withVolume | itfile.ChannelDataFlagInstrument, Instrument: 1, Note: 61, VolPan: 32},
			{What: itfile.ChannelDataFlagNote, Note: 62},
			{What: withVolume, Note: 63, VolPan: 64},
			{What: withVolume, Note: 64, VolPan: 0},
			{What: itfile.ChannelDataFlagNote, Note: 255},
		} {
			data.Patterns[0][row+1].(layout.Row[period.Linear])[0] = cell
		}

		player, err := machine.NewMachine(data, us)
		if err != nil {
			t.Fatal(err)
		}

		defer player.(interface{ Close() error }).Close()
		out := pullOutput(8000)
		for row := range 6 {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			if row >= 4 && out.Stereo.Frames[0][0] != 0 {
				t.Errorf("override %t: row %d should be silent, got %v",
					override,
					row,
					out.Stereo.Frames[0])
			}
		}

		want := [][3]byte{
			{0x90, 60, 32},
			{0x80, 60, 0},
			{0x90, 61, 64},
			{0x80, 61, 0},
			{0x90, 62, 64},
			{0x80, 62, 0},
			{0x90, 63, 127},
			{0x80, 63, 0},
			{0x90, 64, 0},
		}

		if !slices.Equal(host.events, want) {
			t.Errorf("override %t: got %v, want %v",
				override,
				host.events,
				want)
		}
	}
}

func TestITMutedHostedInstrument(t *testing.T) {
	for _, override := range []bool{false, true} {
		data := echoSong(false)
		saved := &filter.SavedPlugin{Shell: 17}
		copy(saved.Type[:], "PtsV")
		data.FilterPlugins = map[int]filter.Info{0: {Saved: saved}}
		data.Patterns[0][0].(layout.Row[period.Linear])[1] = channel.Data[period.Linear]{}
		for _, row := range data.Patterns[0][1:4] {
			clear(row.(layout.Row[period.Linear]))
		}

		data.Patterns[0][4].(layout.Row[period.Linear])[0] = data.Patterns[0][0].(layout.Row[period.Linear])[0]

		host := &hostedInstrument{}
		us := settings.UserSettings{VST2Host: host}
		var midiChannel byte
		if override {
			us.InstrumentRoutes = map[int]uint32{1: 1}
		} else {
			midiChannel = 2
			data.Instruments[0].Inst = instrument.Plugin{MIDIChannel: 3}
			data.Instruments[0].Static.PluginSlot = 1
		}

		player, err := machine.NewMachine(data, us)
		if err != nil {
			t.Fatal(err)
		}

		defer player.(interface{ Close() error }).Close()
		out := pullOutput(8000)
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		if host.level == 0 {
			t.Fatalf("override %t: expected a sounding note before mute",
				override)
		}

		control := player.(interface {
			SetChannelMute(index.Channel, bool) error
		})
		want := [][3]byte{{0x90 | midiChannel, 60, 32}, {0x80 | midiChannel, 60, 0}}
		for row, muted := range []bool{true, true, false, true} {
			if err := control.SetChannelMute(0, muted); err != nil {
				t.Fatal(err)
			}

			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			if !slices.Equal(host.events, want) || host.level != 0 {
				t.Errorf("override %t, row %d: expected one note and release, got %x, level %v",
					override,
					row+1,
					host.events,
					host.level)
			}
		}
	}
}

func TestITMissingPluginRouting(t *testing.T) {
	for _, pluginOnly := range []bool{false, true} {
		data := echoSong(false)
		later := data.FilterPlugins[0]
		later.Slot.Output = 0x80 + 125
		identity := filter.PluginID{Type: [4]byte{'P', 't', 's', 'V'}, Unique: [4]byte{4, 3, 2, 1}}
		missing := filter.Info{Name: "unavailable", Saved: &filter.SavedPlugin{PluginID: identity}}
		data.FilterPlugins = map[int]filter.Info{0: missing, 100: later, 125: missing}
		data.ChannelPlugins = []uint32{1, 101}
		if pluginOnly {
			data.Instruments[0].Inst = instrument.Plugin{MIDIChannel: 1}
			data.Instruments[0].Static.PluginSlot = 1
		}

		var reports []filter.PluginID
		player, err := machine.NewMachine(data, settings.UserSettings{MissingPlugin: func(id filter.PluginID) { reports = append(reports, id) }})
		if err != nil {
			t.Fatal(err)
		}

		if len(reports) != 1 || reports[0] != identity {
			t.Fatalf("missing ID reports: %v",
				reports)
		}

		control := player.(machine.PluginControl)
		if control.SetPluginParameter(1, 0, 0) || control.SetPluginParameter(2, 0, 0) || !control.SetPluginParameter(101, 0, 1) {
			t.Fatal("incorrect automation slot numbering")
		}

		out := pullOutput(8000)
		out.StereoSeparation = 1
		for tick := range 3 {
			if tick == 1 && !control.SetPluginParameter(101, 4, 0) {
				t.Fatal("live automation failed")
			}

			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			frame := out.Stereo.Frames[0]
			if tick == 0 && (frame[0] > 1e-6) == pluginOnly || tick == 2 && (frame[0] <= 1e-6 || math.Abs(float64(frame[1])) > 1e-6) {
				t.Fatalf("sampleless %t tick %d dry or delayed return %v",
					pluginOnly,
					tick,
					frame)
			}
		}
	}
}

func TestITEchoRouting(t *testing.T) {
	var shared volume.Volume
	for _, split := range []bool{false, true} {
		player, err := machine.NewMachine(echoSong(split), settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(8000)
		out.StereoSeparation = 1
		var first volume.Volume
		for tick := range 5 {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			frame := out.Stereo.Frames[0]
			if tick == 2 {
				first = frame[1]
				if !split {
					shared = first
				}

				if first <= 0 || split && 2*first != shared {
					t.Fatalf("split=%t first return %v shared %v",
						split,
						frame,
						shared)
				}
			}

			var want mixing.StereoFrame
			if tick == 2 || tick == 3 && split {
				want[1] = first
			} else if tick == 4 {
				want[0] = first / 2
			}

			if math.Abs(float64(frame[0]-want[0])) > 1e-6 || math.Abs(float64(frame[1]-want[1])) > 1e-6 {
				t.Fatalf("split=%t tick=%d got %v want %v",
					split,
					tick,
					frame,
					want)
			}
		}
	}
}

func echoRampSong() *layout.Song[period.Linear] {
	data := echoSong(false)
	for slot := range 2 {
		data.Patterns[0][1].(layout.Row[period.Linear])[slot] = channel.Data[period.Linear]{}
		payload := data.Instruments[slot].Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning])
		payload.Sample = pcm.NewSample([]byte{96}, 1, 1, pcm.SampleDataFormat8BitSigned)
	}

	return data
}

func TestITEchoSourceRoutes(t *testing.T) {
	identity := mixing.BusMatrix{{1}, {0, 1}}
	render := func(routes mixing.SourceRoutes, drain bool) []mixing.StereoFrame {
		t.Helper()
		player, err := machine.NewMachine(echoRampSong(), settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		graph, err := mixing.NewBusGraph([]mixing.Bus{
			{Kind: mixing.MasterBus, Channels: 2},
			{Kind: mixing.AuxiliaryBus, Channels: 2, Effects: []mixing.BusEffect{mixing.Delay(1, 1, 0)}, Sends: []mixing.BusSend{{To: 0, Matrix: identity}}},
		}, 160)
		if err != nil {
			t.Fatal(err)
		}

		plan, err := graph.PrepareSources(routes)
		if err != nil {
			t.Fatal(err)
		}

		if err := graph.SetSources(plan); err != nil {
			t.Fatal(err)
		}

		out := pullOutput(8000)
		out.StereoSeparation = 1
		out.Stereo.Graph = graph
		var frames []mixing.StereoFrame
		for len(frames) < 800 {
			if drain && len(frames) > 0 {
				if !out.Stereo.Drain() {
					t.Fatalf("echo stopped at frame %d",
						len(frames))
				}
			} else if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			frames = append(frames, out.Stereo.Frames...)
		}

		return frames[:800]
	}

	ref := render(mixing.SourceRoutes{}, false)
	if ref[320][1] == 0 || ref[480][1] == 0 || ref[640][0] == 0 {
		t.Fatal("missing reference cross echo, sample tail or feedback")
	}

	for _, mute := range []bool{false, true} {
		routes := mixing.SourceRoutes{
			Instruments: map[int][]mixing.BusSend{
				2: {{To: 1, Matrix: mixing.BusMatrix{{0, 1}, {1}}}},
			},
		}

		if mute {
			routes.Instruments[1] = []mixing.BusSend{{To: 0, Matrix: identity}}
			routes.Slots = map[int][]mixing.BusSend{0: nil}
		}

		for _, drain := range []bool{false, true} {
			for frame, got := range render(routes, drain) {
				var want mixing.StereoFrame
				if !mute {
					want = mixing.StereoFrame{ref[frame][0] / 2, ref[frame][1] / 2}
				}

				if frame > 0 {
					want[0] += ref[frame-1][1] / 2
					want[1] += ref[frame-1][0] / 2
				}

				if got != want {
					t.Errorf("mute=%t drain=%t frame %d: got %v, want %v",
						mute,
						drain,
						frame,
						got,
						want)
					break
				}
			}
		}
	}
}

func TestITEndRampRouting(t *testing.T) {
	var reference []byte
	for _, mode := range []string{"ticks", "stereo", "premix"} {
		player, err := machine.NewMachine(echoRampSong(), settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(8000)
		out.StereoSeparation = 1
		var rendered []byte
		if mode == "premix" {
			out.Stereo = nil
			out.ReusePremix = true
			out.OnGenerate = func(premix *output.PremixData) {
				rendered = append(rendered, out.Mixer().Flatten(premix.SamplesLen, premix.Data, premix.MixerVolume, sampling.Format16BitLESigned)...)
			}
		}

		var first volume.Volume
		for tick := range 4 {
			switch {
			case tick == 0 || mode == "ticks":
				if err := player.Tick(out); err != nil {
					t.Fatal(err)
				}
			case mode == "stereo":
				if !out.Stereo.Drain() {
					t.Fatal("lost routed voice tail")
				}
			case mode == "premix":
				ok, err := player.(interface {
					DrainPremix(*sampler.Sampler) (bool, error)
				}).DrainPremix(out)
				if !ok || err != nil {
					t.Fatalf("lost premix residual: %v", err)
				}
			}

			if out.Stereo == nil {
				continue
			}

			rendered = out.Stereo.AppendPCM16LE(rendered)
			for frame, pair := range out.Stereo.Frames {
				if tick == 2 && frame == 0 {
					first = pair[1]
				}

				if math.Abs(float64(pair[0])) > 1e-6 || tick < 2 && pair[1] != 0 || tick >= 2 && (first <= 0 || math.Abs(float64(pair[1]-first)) > 1e-6) {
					t.Fatalf("%s tick %d frame %d got %v want right %v",
						mode,
						tick,
						frame,
						pair,
						first)
				}

				first -= first / 256
			}
		}

		if mode == "ticks" {
			reference = rendered
		} else if len(rendered) < len(reference) || !slices.Equal(rendered[:len(reference)], reference) {
			t.Fatalf("%s: routed drain differs from ticks (%d bytes vs %d)",
				mode,
				len(rendered),
				len(reference))
		}
	}
}

func TestITEchoLifetime(t *testing.T) {
	data := echoSong(false)
	data.Instruments[2].Static.Volume = 0
	data.Instruments[2].Static.PluginSlot = 2
	data.Patterns[0][1].(layout.Row[period.Linear])[0] = channel.Data[period.Linear]{What: itfile.ChannelDataFlagNote | itfile.ChannelDataFlagInstrument, Note: 60, Instrument: 3}
	var want []byte
	for _, mode := range []string{"ticks", "stereo", "premix", "seek"} {
		var user settings.UserSettings
		user.Reset()
		if mode == "seek" {
			user.Start.Row.Set(2)
		}

		player, err := machine.NewMachine(data, user)
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(8000)
		out.StereoSeparation = 1
		var pcm16 []byte
		if mode == "premix" {
			out.Stereo = nil
			out.ReusePremix = true
			out.OnGenerate = func(premix *output.PremixData) {
				pcm16 = append(pcm16, out.Mixer().Flatten(premix.SamplesLen, premix.Data, premix.MixerVolume, sampling.Format16BitLESigned)...)
			}
		}

		for block := 0; len(pcm16) < 641*4 && block < 12; block++ {
			switch {
			case block < 2 || mode == "ticks" || mode == "seek":
				if err := player.Tick(out); err != nil {
					t.Fatal(err)
				}
			case mode == "stereo":
				if !out.Stereo.Drain() {
					t.Fatal("missing stereo echo tail")
				}
			case mode == "premix":
				ok, err := player.(interface {
					DrainPremix(*sampler.Sampler) (bool, error)
				}).DrainPremix(out)
				if err != nil || !ok {
					t.Fatalf("missing premix echo tail: %v",
						err)
				}
			}

			if out.Stereo != nil {
				pcm16 = out.Stereo.AppendPCM16LE(pcm16)
			}
		}

		if len(pcm16) < 641*4 {
			t.Fatalf("%s: incomplete tail",
				mode)
		}

		pcm16 = pcm16[:641*4]
		switch mode {
		case "ticks":
			want = pcm16
			if slices.Equal(want[320*4:321*4], make([]byte, 4)) || slices.Equal(want[640*4:], make([]byte, 4)) {
				t.Fatal("instrument change discarded feedback")
			}
		case "seek":
			if !slices.Equal(pcm16, make([]byte, len(pcm16))) {
				t.Fatal("new start inherited delay memory")
			}
		default:
			if !slices.Equal(pcm16, want) {
				t.Fatalf("%s drain changed delayed output",
					mode)
			}
		}
	}
}

func TestITFilterGain(t *testing.T) {
	for _, mono := range []bool{false, true} {
		for _, useEnvelope := range []bool{false, true} {
			var players [4]machine.MachineTicker
			var outputs [4]*sampler.Sampler
			var stats mixing.Telemetry
			for path := range players {
				data := (itWorkload{channels: 4, speed: 1, noteRows: 64}).song()
				for slot, inst := range data.Instruments[:4] {
					payload := inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPan.Panning])
					if mono {
						payload.Sample = sequenceSample(1)
					}

					inst.Static.VoiceFilter = filter.Info{Name: "itresonant", Params: filter.ITResonantFilterParams{Cutoff: 0xa0, Resonance: 0xf0}}
					if path == 0 {
						continue
					}

					if useEnvelope {
						payload.VolEnv = envelope.Envelope[itVolume.Volume]{Enabled: true, Length: 4, Values: []envelope.Point[itVolume.Volume]{{Y: 64, Length: 1}, {Pos: 1, Y: 0, Length: 1}, {Pos: 2, Y: 32, Length: 1}, {Pos: 3, Y: 64, Length: 1}, {Pos: 4, Y: 64}}}
					} else {
						for row, level := range []byte{0, 8, 16} {
							cell := &data.Patterns[0][row+1].(layout.Row[period.Linear])[slot]
							cell.What = itfile.ChannelDataFlagVolPan
							cell.VolPan = level
						}
					}
				}

				player, err := machine.NewMachine(data, settings.UserSettings{})
				if err != nil {
					t.Fatal(err)
				}

				players[path] = player
				outputs[path] = pullOutput(16000)
				outputs[path].Stereo.DisableBlockVoices = path <= 1
			}

			outputs[3].Workers = voiceWorkers(t, 2, 4, 320)
			outputs[3].Stereo.Telemetry = &stats
			for tick, scale := range []volume.Volume{1, 0, 0.5, 1} {
				for path, player := range players {
					if err := player.Tick(outputs[path]); err != nil {
						t.Fatal(err)
					}

					if path == 0 {
						continue
					}

					for frame, dry := range outputs[0].Stereo.Frames {
						want := mixing.StereoFrame{dry[0] * scale, dry[1] * scale}
						if got := outputs[path].Stereo.Frames[frame]; got != want {
							t.Fatalf("mono=%t envelope=%t path=%d tick=%d frame=%d got %v want %v",
								mono,
								useEnvelope,
								path,
								tick,
								frame,
								got,
								want)
						}
					}
				}
			}

			if stats.BackgroundVoices == 0 {
				t.Fatal("parallel path not used")
			}
		}
	}
}

func TestITWorkers(t *testing.T) {
	type positioned interface{ GetPosition() machine.Position }

	for _, count := range []int{1, 2, 4} {
		t.Run(fmt.Sprintf("Workers%d", count), func(t *testing.T) {
			work := itWorkload{
				channels:  8,
				speed:     4,
				noteRows:  2,
				envelopes: true,
				retrigger: true,
			}

			var user settings.UserSettings
			user.Reset()
			user.CubicInterpolation = true
			if count == 2 {
				user.VoiceBudget = settings.VoiceBudget{
					MaxPhysical:        6,
					ResetAndFadeFrames: 8,
				}
			}

			var players [2]machine.MachineTicker
			var outputs [2]*sampler.Sampler
			var stats [2]mixing.Telemetry
			var pcm16 [2][]byte
			for index := range players {
				player, err := machine.NewMachine(work.song(), user)
				if err != nil {
					t.Fatal(err)
				}

				players[index] = player
				outputs[index] = pullOutput(24000)
				outputs[index].Stereo.Telemetry = &stats[index]
			}

			outputs[1].Workers = voiceWorkers(t, count, 7, 480)
			for tick := range 256 {
				for index, player := range players {
					if err := player.Tick(outputs[index]); err != nil {
						t.Fatal(tick, err)
					}

					pcm16[index] = outputs[index].Stereo.AppendPCM16LE(pcm16[index][:0])
				}

				if !slices.Equal(outputs[0].Stereo.Frames, outputs[1].Stereo.Frames) || !slices.Equal(pcm16[0], pcm16[1]) {
					t.Fatalf("tick %d: audio changed",
						tick)
				}

				if players[0].(positioned).GetPosition() != players[1].(positioned).GetPosition() ||
					stats[0].Voices != stats[1].Voices || stats[0].VoiceSteals != stats[1].VoiceSteals ||
					stats[0].VoiceBlocks.Count() != stats[1].VoiceBlocks.Count() || stats[0].Fallbacks != stats[1].Fallbacks {
					t.Fatalf("tick %d: tracker state or block accounting changed",
						tick)
				}
			}

			for index, player := range players {
				if err := player.Tick(outputs[index]); !errors.Is(err, song.ErrStopSong) {
					t.Fatal("unexpected song end", err)
				}
			}

			if stats[0].WorkerVoices != 0 || stats[1].WorkerVoices == 0 || stats[1].VoiceSteals == 0 {
				t.Fatal("missing worker or past-note coverage", stats[1].WorkerVoices, stats[1].VoiceSteals)
			}

			if (stats[1].BackgroundVoices > 0) != (count > 1) {
				t.Fatalf("width %d: got %d background voices",
					count,
					stats[1].BackgroundVoices)
			}

			t.Logf("%d worker voices, %d steals",
				stats[1].WorkerVoices,
				stats[1].VoiceSteals)
		})
	}
}

func TestITWorkerCost(t *testing.T) {
	pool := voiceWorkers(t, 2, 2, 160)
	for _, test := range []struct {
		mode     sampling.Mode
		filtered bool
		parallel bool
	}{
		{sampling.Linear, false, false},
		{sampling.Linear, true, true},
		{sampling.Cubic, false, true},
		{sampling.SINC8, false, true},
	} {
		data := (itWorkload{channels: 2, speed: 4, noteRows: 4, envelopes: test.filtered}).song()
		for _, instrument := range data.Instruments {
			instrument.Static.Resampler = sampling.NewResampler(test.mode)
		}

		player, err := machine.NewMachine(data, settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		var stats mixing.Telemetry
		out := pullOutput(8000)
		out.Workers = pool
		out.Stereo.Telemetry = &stats
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		if stats.WorkerVoices != 2 || (stats.BackgroundVoices > 0) != test.parallel {
			t.Fatalf("mode %v filtered=%t: jobs %d background %d",
				test.mode,
				test.filtered,
				stats.WorkerVoices,
				stats.BackgroundVoices)
		}
	}
}

func TestITLiveWorkers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pool := voiceWorkers(t, 4, 16, 960)
		for _, stereo := range []bool{true, false} {
			var stats mixing.Telemetry
			var queued int64
			reads := 0
			pool.SetPlaybackQueue(func() int64 {
				reads++
				return queued
			})

			work := itWorkload{channels: 8, speed: 4, noteRows: 4, envelopes: true}
			player, reference := work.player(t), work.player(t)
			out, serial := pullOutput(48000), pullOutput(48000)
			var got, want []byte
			out.Workers = pool
			if stereo {
				out.Stereo.Telemetry = &stats
				out.OnStereo = func(render.RowRender, *mixing.StereoMixer) { time.Sleep(40 * time.Millisecond) }
			} else {
				out.Stereo, serial.Stereo = nil, nil
				out.Mixer().Telemetry = &stats
				serial.OnGenerate = func(data *output.PremixData) {
					want = serial.Mixer().Flatten(data.SamplesLen, data.Data, data.MixerVolume, sampling.Format16BitLESigned)
				}
				out.OnGenerate = func(data *output.PremixData) {
					got = out.Mixer().Flatten(data.SamplesLen, data.Data, data.MixerVolume, sampling.Format16BitLESigned)
					time.Sleep(40 * time.Millisecond)
				}
			}

			for tick := range 19 {
				queued = 4800
				switch tick {
				case 2, 15, 17:
					queued = 0
				case 16:
					out.SampleRate, serial.SampleRate = 24000, 24000
				case 18:
					for _, current := range []machine.MachineTicker{player, reference} {
						if err := current.(machine.TransportControl).SeekBeat(0); err != nil {
							t.Fatal(err)
						}
					}
				}

				jobs, background := stats.WorkerVoices, stats.BackgroundVoices
				if err := reference.Tick(serial); err != nil {
					t.Fatal(err)
				}

				if err := player.Tick(out); err != nil {
					t.Fatal(err)
				}

				if stereo && !slices.Equal(out.Stereo.Frames, serial.Stereo.Frames) || !stereo && (len(got) == 0 || !slices.Equal(got, want)) {
					t.Fatalf("stereo=%t tick=%d: output differs from inline",
						stereo,
						tick)
				}

				wantHelpers := tick >= 2 && tick < 14 || tick == 15 || tick == 17
				if reads != tick+1 || (stats.BackgroundVoices > background) != wantHelpers || (stats.WorkerVoices > jobs) != wantHelpers {
					t.Fatalf("stereo=%t tick=%d: queue reads %d, jobs=%d, helpers=%d",
						stereo,
						tick,
						reads,
						stats.WorkerVoices-jobs,
						stats.BackgroundVoices-background)
				}
			}
		}
	})
}

func TestITWorkerSends(t *testing.T) {
	var players [2]machine.MachineTicker
	outputs := [2]*sampler.Sampler{pullOutput(48000), pullOutput(48000)}
	var stats mixing.Telemetry
	outputs[1].Workers = voiceWorkers(t, 4, 11, 960)
	outputs[1].Stereo.Telemetry = &stats
	for index := range players {
		data := (itWorkload{channels: 8, speed: 4, noteRows: 2, envelopes: true}).song()
		data.ChannelPlugins = []uint32{1, 0, 2, 1, 0, 2, 1, 0}
		data.FilterPlugins = echoSong(false).FilterPlugins
		player, err := machine.NewMachine(data, settings.UserSettings{EnableNewNoteActions: true})
		if err != nil {
			t.Fatal(err)
		}

		players[index] = player
	}

	for tick := range 32 {
		for index, player := range players {
			if err := player.Tick(outputs[index]); err != nil {
				t.Fatal(err)
			}
		}

		if !slices.Equal(outputs[0].Stereo.Frames, outputs[1].Stereo.Frames) {
			t.Fatalf("tick %d: worker sends changed stereo output",
				tick)
		}

		if tick == 0 && stats.BackgroundVoices == 0 {
			t.Fatal("alternating effect sends prevented parallel rendering")
		}
	}
}

func TestWorkerBusReduction(t *testing.T) {
	work := itWorkload{channels: 8, speed: 4, noteRows: 2, envelopes: true}
	players := [2]machine.MachineTicker{work.player(t), work.player(t)}
	outputs := [2]*sampler.Sampler{pullOutput(8000), pullOutput(8000)}
	identity := mixing.BusMatrix{{1}, {0, 1}}
	for index, out := range outputs {
		graph, err := mixing.NewBusGraph([]mixing.Bus{
			{Kind: mixing.InstrumentBus, Channels: 2, Sends: []mixing.BusSend{{To: 2, Matrix: identity}}},
			{Kind: mixing.AuxiliaryBus, Channels: 2, Effects: []mixing.BusEffect{mixing.Delay(19, 2, 0.5)}, Sends: []mixing.BusSend{{To: 2, Matrix: mixing.BusMatrix{{}, {}, {1}, {0, 1}}}}},
			{Kind: mixing.MasterBus, Channels: 4},
		}, 160)
		if err != nil {
			t.Fatal(err)
		}

		routes := mixing.SourceRoutes{
			Slots:       map[int][]mixing.BusSend{1: {}},
			Instruments: make(map[int][]mixing.BusSend),
		}

		for instrument := 1; instrument <= 4*work.channels; instrument++ {
			if instrument%3 != 0 {
				routes.Instruments[instrument] = []mixing.BusSend{
					{To: 0, Matrix: identity},
					{To: 1, Matrix: mixing.BusMatrix{{0, -0.5}, {0.75}}},
				}
			}
		}

		plan, err := graph.PrepareSources(routes)
		if err != nil {
			t.Fatal(err)
		}

		if err := graph.SetSources(plan); err != nil {
			t.Fatal(err)
		}

		out.Stereo.Graph = graph
		if index == 1 {
			out.Workers = voiceWorkers(t, 3, 11, 160)
		}
	}

	var stats mixing.Telemetry
	outputs[1].Stereo.Telemetry = &stats
	compare := func() {
		t.Helper()
		want, _ := outputs[0].Stereo.Graph.MasterFrames()
		got, _ := outputs[1].Stereo.Graph.MasterFrames()
		if !slices.Equal(want, got) || !slices.Equal(outputs[0].Stereo.Frames, outputs[1].Stereo.Frames) {
			t.Fatal("ordered bus reduction changed the native or folded output")
		}
	}

	for range 256 {
		for index, player := range players {
			if err := player.Tick(outputs[index]); err != nil {
				t.Fatal(err)
			}
		}

		compare()
	}

	if stats.BackgroundVoices == 0 || !outputs[0].Stereo.Drain() || !outputs[1].Stereo.Drain() {
		t.Fatal("expected worker contributions and a shared delay tail")
	}

	compare()
	if outputs[0].Stereo.Drain() || outputs[1].Stereo.Drain() {
		t.Fatal("delay outlived its declared tail")
	}
}

func TestWorkerPremix(t *testing.T) {
	pool := voiceWorkers(t, 3, 5, 480)
	work := itWorkload{channels: 6, speed: 4, noteRows: 2, envelopes: true}
	for _, channels := range []int{1, 2, 4} {
		for _, reuse := range []bool{false, true} {
			var pcm16 [2][]byte
			var outputs [2]*sampler.Sampler
			players := [2]machine.MachineTicker{work.player(t), work.player(t)}
			for index := range outputs {
				outputs[index] = sampler.NewSampler(24000, channels, 0.5, func(data *output.PremixData) {
					pcm16[index] = outputs[index].Mixer().Flatten(data.SamplesLen, data.Data, data.MixerVolume, sampling.Format16BitLESigned)
				})
				outputs[index].ReusePremix = reuse
			}
			var stats mixing.Telemetry
			outputs[1].Workers = pool
			outputs[1].Mixer().Telemetry = &stats
			for tick := range 24 {
				for index, player := range players {
					if err := player.Tick(outputs[index]); err != nil {
						t.Fatal(err)
					}
				}

				if len(pcm16[0]) == 0 || !slices.Equal(pcm16[0], pcm16[1]) || stats.BackgroundVoices == 0 {
					t.Fatalf("tick %d channels=%d reuse=%t: premix mismatch or no workers",
						tick,
						channels,
						reuse)
				}
			}
		}
	}
}

func TestITSteadyTickAllocations(t *testing.T) {
	work := itWorkload{channels: 8, speed: 128, noteRows: 4, envelopes: true}
	for _, mode := range []struct {
		queued int64
		premix bool
	}{
		{0, false},
		{4800, false},
		{0, true},
	} {
		data := work.song()
		profile := *data.MS
		profile.MaxMixChannels = 256
		data.MS = &profile
		data.SampleMix = &song.SampleMix{PreAmp: 0.375}
		data.MixProfile = panning.Compatible
		player, err := machine.NewMachine(data, settings.UserSettings{EnableNewNoteActions: true})
		if err != nil {
			t.Fatal(err)
		}

		out := pullOutput(48000)
		if mode.premix {
			out = sampler.NewSampler(48000, 2, 1, func(*output.PremixData) {})
			out.ReusePremix = true
		} else {
			out.Workers = voiceWorkers(t, 4, 8, 960)
			out.Workers.SetPlaybackQueue(func() int64 { return mode.queued })
		}

		tick := func() {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}
		}

		tick()
		if allocs := testing.AllocsPerRun(100, tick); allocs != 0 {
			t.Fatalf("mode=%+v: %g allocations per steady tick",
				mode,
				allocs)
		}
	}
}

func BenchmarkITRenderLoads(b *testing.B) {
	for _, load := range []struct {
		name string
		rate int
		itWorkload
	}{
		{"Short2", 8000, itWorkload{channels: 2, speed: 4, noteRows: 4}},
		{"Short4", 8000, itWorkload{channels: 4, speed: 4, noteRows: 4}},
		{"Light2", 48000, itWorkload{channels: 2, speed: 4, noteRows: 4}},
		{"Light4", 48000, itWorkload{channels: 4, speed: 4, noteRows: 4}},
		{"Medium8", 48000, itWorkload{channels: 8, speed: 4, noteRows: 4}},
		{"Short16", 8000, itWorkload{channels: 16, speed: 4, noteRows: 8, envelopes: true}},
		{"Filtered16", 48000, itWorkload{channels: 16, speed: 4, noteRows: 8, envelopes: true}},
		{"Dense48", 48000, itWorkload{channels: 48, speed: 4, noteRows: 4}},
	} {
		for _, mode := range []struct {
			name   string
			count  int
			queued func() int64
		}{
			{"Workers0", 0, nil},
			{"Workers2", 2, nil},
			{"Workers4", 4, nil},
			{"Workers6", 6, nil},
			{"Buffered4", 4, func() int64 { return int64(3 * load.rate / 50) }},
			{"Empty4", 4, func() int64 { return 0 }},
		} {
			b.Run(load.name+"/"+mode.name, func(b *testing.B) {
				out := pullOutput(load.rate)
				if mode.count > 0 {
					out.Workers = voiceWorkers(b, mode.count, max(mode.count, 2*load.channels), load.rate/50)
					out.Workers.SetPlaybackQueue(mode.queued)
				}

				var times mixing.BlockTimes
				player := load.player(b)
				b.ReportAllocs()
				for b.Loop() {
					if times.Count() > 0 && times.Count()%256 == 0 {
						b.StopTimer()
						player = load.player(b)
						b.StartTimer()
					}

					start := time.Now()
					if err := player.Tick(out); err != nil {
						b.Fatal(err)
					}

					times.Record(time.Since(start))
				}

				latency := times.Summary()
				b.ReportMetric(float64(latency.P99), "tick-p99-ns")
				b.ReportMetric(float64(latency.Max), "tick-max-ns")
			})
		}
	}
}

func BenchmarkITStress(b *testing.B) {
	for _, workload := range []struct {
		name string
		itWorkload
	}{
		{"HighPolyphony", itWorkload{channels: 48, speed: 4, noteRows: 4}},
		{"RapidRetrigger", itWorkload{channels: 16, speed: 4, noteRows: 1, retrigger: true}},
		{"Envelopes", itWorkload{channels: 16, speed: 4, noteRows: 8, envelopes: true}},
	} {
		for _, mode := range []string{"Scalar", "Block"} {
			b.Run(workload.name+"/"+mode, func(b *testing.B) {
				player := workload.player(b)
				var stats mixing.Telemetry
				out := sampler.NewSampler(48000, 2, 1, nil)
				out.Stereo = &mixing.StereoMixer{DisableBlockVoices: mode == "Scalar", Telemetry: &stats}
				peak := 0
				b.ReportAllocs()
				for b.Loop() {
					err := player.Tick(out)
					if errors.Is(err, song.ErrStopSong) {
						b.StopTimer()
						player = workload.player(b)
						b.StartTimer()
						err = player.Tick(out)
					}
					if err != nil {
						b.Fatal(err)
					}
					voices := stats.Voices
					peak = max(peak, voices.Physical+voices.Virtual+voices.Draining)
				}
				times := stats.OutputBlocks.Summary()
				b.ReportMetric(float64(peak), "peak-voices")
				b.ReportMetric(float64(times.Median), "render-median-ns")
				b.ReportMetric(float64(times.P99), "render-p99-ns")
				b.ReportMetric(float64(times.Max), "render-max-ns")
				if mode == "Block" && stats.VoiceBlocks.Count() == 0 {
					b.Fatal("no block rendering")
				}
			})
		}
	}
}

func TestITStereoStress(t *testing.T) {
	work := itWorkload{channels: 32, speed: 4, noteRows: 2, envelopes: true, retrigger: true}
	for _, width := range []float32{1, .5} {
		result := compareStereo(t, func() machine.MachineTicker { return work.player(t) }, width, true)
		if !result.stereo || result.peakPast == 0 || result.peakFading == 0 || result.steals == 0 || result.blocks == 0 {
			t.Fatalf("missing stereo, past notes, fading voices, replacements or blocks: %+v", result)
		}
	}
}
