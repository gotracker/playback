package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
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
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/output"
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

func voiceWorkers(tb testing.TB, count, voices, frames int) *mixing.VoiceWorkers {
	tb.Helper()
	pool, err := mixing.NewVoiceWorkers(count, voices, frames)
	if err != nil {
		tb.Fatal(err)
	}

	tb.Cleanup(pool.Close)
	return pool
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
				outputs[index] = pullOutput(8000)
				outputs[index].Stereo.Telemetry = &stats[index]
			}

			outputs[1].Workers = voiceWorkers(t, count, 7, 160)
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

			t.Logf("%d worker voices, %d steals",
				stats[1].WorkerVoices,
				stats[1].VoiceSteals)
		})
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
			out.Workers = voiceWorkers(t, 3, 5, 160)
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

	if stats.WorkerVoices == 0 || !outputs[0].Stereo.Drain() || !outputs[1].Stereo.Drain() {
		t.Fatal("expected worker contributions and a shared delay tail")
	}

	compare()
	if outputs[0].Stereo.Drain() || outputs[1].Stereo.Drain() {
		t.Fatal("delay outlived its declared tail")
	}
}

func TestWorkerPremix(t *testing.T) {
	pool := voiceWorkers(t, 3, 5, 160)
	work := itWorkload{channels: 6, speed: 4, noteRows: 2, envelopes: true}
	for _, channels := range []int{1, 2, 4} {
		for _, reuse := range []bool{false, true} {
			var pcm16 [2][]byte
			var outputs [2]*sampler.Sampler
			players := [2]machine.MachineTicker{work.player(t), work.player(t)}
			for index := range outputs {
				outputs[index] = sampler.NewSampler(8000, channels, 0.5, func(data *output.PremixData) {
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

				if len(pcm16[0]) == 0 || !slices.Equal(pcm16[0], pcm16[1]) || stats.WorkerVoices == 0 {
					t.Fatalf("tick %d channels=%d reuse=%t: premix mismatch or no workers",
						tick,
						channels,
						reuse)
				}
			}
		}
	}
}

func BenchmarkITRenderLoads(b *testing.B) {
	for _, load := range []struct {
		name string
		itWorkload
	}{
		{"Light4", itWorkload{channels: 4, speed: 4, noteRows: 4}},
		{"Filtered16", itWorkload{channels: 16, speed: 4, noteRows: 8, envelopes: true}},
		{"Dense48", itWorkload{channels: 48, speed: 4, noteRows: 4}},
	} {
		for _, count := range []int{0, 2, 4, 6} {
			b.Run(fmt.Sprintf("%s/Workers%d", load.name, count), func(b *testing.B) {
				out := pullOutput(48000)
				if count > 0 {
					out.Workers = voiceWorkers(b, count, 2*load.channels, 960)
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
