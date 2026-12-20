package main

import (
	"context"
	"errors"
	"slices"
	"testing"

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
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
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

func stressEnvelope[Value ~uint8 | ~int8](values ...Value) envelope.Envelope[Value] {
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

	if stats.Underruns != misses || out.Stereo.Frames[0] == (mixing.StereoFrame{}) {
		t.Fatal("playback did not recover cleanly")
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
