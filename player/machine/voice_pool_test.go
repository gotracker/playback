package machine

import (
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/output"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/pull"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice/component"
	"github.com/gotracker/playback/voice/pcm"
)

type budgetPeriod struct{ stubPeriodCalc }

func (budgetPeriod) GetSamplerAdd(stubPeriod, frequency.Frequency, frequency.Frequency) float64 {
	return 0.227
}

type budgetVoice struct {
	stereoTestVoice
	level volume.Volume
	done  bool
}

func (source *budgetVoice) VirtualSample() (int, filter.Filter) { return 2, nil }
func (source *budgetVoice) GetFinalVolume() volume.Volume       { return source.level }
func (source *budgetVoice) IsDone() bool                        { return source.done }

func TestVoiceBudget(t *testing.T) {
	for _, direct := range []bool{false, true} {
		engine := premixFixture(2)
		engine.ms.PeriodConverter = budgetPeriod{}
		var priority [3]int
		budget := settings.VoiceBudget{
			MaxPhysical: 1,
			HoldTicks:   2,
			Hysteresis:  0.1,
			Priority:    func(slot int) int { return priority[slot] },
		}

		if err := engine.pool.prepare(engine.VoiceSlots(), budget); err != nil {
			t.Fatal(err)
		}

		voices := [3]budgetVoice{{level: 0.1}, {level: 0.5}, {level: 0.5}}
		for slot := range voices {
			engine.voiceChannel(slot).StartVoice(&voices[slot], nil)
		}

		var stats mixing.Telemetry
		out := sampler.NewSampler(129, 2, 1, nil)
		out.ReusePremix = true
		if direct {
			out.Stereo = &mixing.StereoMixer{Telemetry: &stats}
		} else {
			out.Mixer().Telemetry = &stats
		}

		var samples [3]int
		for tick, winner := range []int{0, 0, 1, 1, 1, 2, 2, 1, 0} {
			switch tick {
			case 3:
				voices[2].level = 1
			case 4:
				voices[2].level = 0.54
			case 5:
				voices[2].level = 0.56
			case 6:
				priority[1] = 1
			case 8:
				engine.actualOutputs[0].BeginNote()
			}

			if err := engine.Render(out); err != nil {
				t.Fatal(err)
			}

			raw := int64((227<<32)/1000) * int64(129*(tick+1))
			cursor := sampling.Pos{Pos: int(raw >> 32)}
			cursor.SetPhase(uint32(raw))

			samples[winner] += 129
			for slot := range voices {
				current := &voices[slot]
				if current.pos != cursor || current.samples != samples[slot] || current.ticks != tick+1 {
					t.Fatalf("direct=%v tick %d slot %d: cursor %v vs %v, reads %d vs %d, ticks %d",
						direct,
						tick,
						slot,
						current.pos,
						cursor,
						current.samples,
						samples[slot],
						current.ticks)
				}
			}

			if stats.Voices != (mixing.VoiceCounts{
				Physical:   1,
				Virtual:    2,
				Foreground: 1,
				PastNotes:  2,
			}) {
				t.Fatal(stats.Voices)
			}
		}

		if allocs := testing.AllocsPerRun(100, func() {
			if err := engine.Render(out); err != nil {
				t.Fatal(err)
			}
		}); allocs != 0 {
			t.Fatalf("direct=%v: warmed budget allocated %g objects",
				direct,
				allocs)
		}
	}
}

func TestVoiceBudgetSettings(t *testing.T) {
	for _, budget := range []settings.VoiceBudget{
		{MaxPhysical: -1},
		{HoldTicks: -1},
		{ProtectTicks: -1},
		{ResetAndFadeFrames: -1},
		{Hysteresis: -1},
		{Hysteresis: math.NaN()},
		{Hysteresis: math.Inf(1)},
	} {
		var pool voicePool
		if err := pool.prepare(2, budget); err == nil {
			t.Fatalf("accepted invalid voice budget: %+v",
				budget)
		}
	}

	var user settings.UserSettings
	user.VoiceBudget.MaxPhysical = 1
	user.Reset()
	var pool voicePool
	if err := pool.prepare(2, user.VoiceBudget); err != nil || pool.slots != nil || pool.candidates != nil {
		t.Fatal("reset must bypass scheduling", err)
	}
}

func TestVoiceBudgetSpareCapacity(t *testing.T) {
	engine := premixFixture(2)
	if err := engine.pool.prepare(3, settings.VoiceBudget{MaxPhysical: 1, HoldTicks: 4}); err != nil {
		t.Fatal(err)
	}

	voices := [3]budgetVoice{{level: 1}, {level: 0.5}, {level: 1}}
	for slot := range voices {
		engine.voiceChannel(slot).StartVoice(&voices[slot], nil)
	}

	var stats mixing.Telemetry
	out := sampler.NewSampler(4, 2, 1, nil)
	out.Stereo = &mixing.StereoMixer{Telemetry: &stats}
	if err := engine.Render(out); err != nil {
		t.Fatal(err)
	}

	voices[0].done = true
	if err := engine.Render(out); err != nil {
		t.Fatal(err)
	}
	if voices[0].samples != 4 || voices[1].samples != 0 || voices[2].samples != 4 || stats.Voices.Physical != 1 {
		t.Fatal("loudest held voice did not fill the vacant slot", stats.Voices)
	}

	for slot := range engine.virtualOutputs {
		engine.virtualOutputs[slot].OutputFilter = filter.NewAmigaLPF(48000)
	}

	if err := engine.Render(out); err != nil {
		t.Fatal(err)
	}

	if voices[1].samples != 4 || voices[2].samples != 8 || stats.Voices.Physical != 2 || stats.Voices.Virtual != 0 {
		t.Fatal("exact filter histories must take precedence over the budget", stats.Voices)
	}
}

func TestVoiceBudgetWetOnly(t *testing.T) {
	engine := premixFixture(1)
	if err := engine.pool.prepare(2, settings.VoiceBudget{MaxPhysical: 1, HoldTicks: 1}); err != nil {
		t.Fatal(err)
	}

	voices := [2]budgetVoice{{level: 1}, {level: 0.75}}
	for slot := range voices {
		engine.voiceChannel(slot).StartVoice(&voices[slot], nil)
	}

	identity := mixing.BusMatrix{{1}, {0, 1}}
	graph, err := mixing.NewBusGraph([]mixing.Bus{
		{Kind: mixing.AuxiliaryBus, Channels: 2, Sends: []mixing.BusSend{{To: 1, Matrix: identity}}},
		{Kind: mixing.MasterBus, Channels: 2},
	}, 16)
	if err != nil {
		t.Fatal(err)
	}

	plan, err := graph.PrepareSources(mixing.SourceRoutes{Slots: map[int][]mixing.BusSend{
		0: {{To: 1, Matrix: mixing.BusMatrix{{0.25}}}}, 1: {{To: 0, Matrix: identity}},
	}})
	if err != nil || graph.SetSources(plan) != nil {
		t.Fatal(err)
	}

	out := sampler.NewSampler(16, 2, 1, nil)
	out.Stereo = &mixing.StereoMixer{Graph: graph}
	for range 2 {
		if err := engine.Render(out); err != nil {
			t.Fatal(err)
		}
	}

	if voices[0].samples != 16 || voices[1].samples != 16 || out.Stereo.Frames[0] == (mixing.StereoFrame{}) {
		t.Fatal("wet-only voice did not win after foreground attack")
	}
}

type resetFilter struct {
	*filter.AmigaLPF
	resets int
}

func (stage *resetFilter) Filter(input volume.Matrix) volume.Matrix { return input }
func (stage *resetFilter) ResetHistory()                            { stage.resets++ }

type tailFilter struct {
	*filter.AmigaLPF
	frames int
	calls  int
	last   volume.Matrix
}

func (stage *tailFilter) TailFrames() int { return stage.frames }

func (stage *tailFilter) Filter(input volume.Matrix) volume.Matrix {
	stage.calls++
	if input.StaticMatrix != (volume.StaticMatrix{}) {
		stage.last = input
	}

	return stage.last
}

func TestVoiceTail(t *testing.T) {
	for _, direct := range []bool{false, true} {
		engine := premixFixture(0)
		current := &budgetVoice{level: 1}
		engine.actualOutputs[0].StartVoice(current, nil)
		stage := &tailFilter{AmigaLPF: filter.NewAmigaLPF(48000), frames: 6}
		engine.actualOutputs[0].PluginFilter = stage
		var stats mixing.Telemetry
		var stem mixing.MixBuffer
		out := sampler.NewSampler(4, 2, 1, func(data *output.PremixData) { stem = data.Data[0][0].Data })
		out.ReusePremix = true
		if direct {
			out.OnGenerate = nil
			out.Stereo = &mixing.StereoMixer{Telemetry: &stats}
		} else {
			out.Mixer().Telemetry = &stats
		}

		for tick, audible := range []int{4, 4, 2, 0} {
			if err := engine.Render(out); err != nil {
				t.Fatal(err)
			}

			current.done = true
			for frame := range 4 {
				var heard bool
				if direct {
					heard = out.Stereo.Frames[frame] != (mixing.StereoFrame{})
				} else {
					heard = stem[frame].StaticMatrix != (volume.StaticMatrix{})
				}

				if heard != (frame < audible) {
					t.Fatal(direct, tick, frame, heard)
				}
			}

			if (tick == 1 || tick == 2) && stats.Voices.Draining != 1 {
				t.Fatal("expected draining voice", stats.Voices)
			}
		}

		if current.ticks != 1 || current.samples != 4 || stage.calls != 10 || stats.Voices.Free != 1 {
			t.Fatal(current.ticks, current.samples, stage.calls, stats.Voices)
		}
	}
}

type tailLayoutVoice struct {
	errorRenderVoice
	source component.Sampler[stubPeriod, stubGV, stubGV]
}

func (current *tailLayoutVoice) GetSample(pos sampling.Pos) volume.Matrix {
	return current.source.GetSample(pos)
}

func (current *tailLayoutVoice) PrepareMonoVoice() (mixing.MonoSource, mixing.MonoStage, bool) {
	return &current.source, mixing.MonoStage{Gain: 1}, true
}

func (current *tailLayoutVoice) PrepareBlockVoice() (mixing.BlockSource, mixing.BlockStage, bool) {
	return &current.source, mixing.BlockStage{Gain: 1}, true
}

type tailLayoutFilter struct {
	*filter.AmigaLPF
	channels int
}

func (*tailLayoutFilter) TailFrames() int { return 1 }

func (stage *tailLayoutFilter) Filter(input volume.Matrix) volume.Matrix {
	stage.channels = input.Channels
	return stage.AmigaLPF.Filter(input)
}

func TestVoiceTailLayout(t *testing.T) {
	for _, channels := range []int{1, 2, 4} {
		for _, direct := range []bool{false, true} {
			for _, scalar := range []bool{false, true} {
				engine := premixFixture(0)
				data := make([]byte, 8*channels)
				for frame := range 8 {
					data[frame*channels+channels-1] = 64
				}

				var current tailLayoutVoice
				current.source.Setup(component.SamplerSettings[stubPeriod, stubGV, stubGV]{
					Sample:    pcm.NewSample(data, 8, channels, pcm.SampleDataFormat8BitSigned),
					MixVolume: 1,
				})
				stage := &tailLayoutFilter{AmigaLPF: filter.NewAmigaLPF(4)}
				engine.actualOutputs[0].StartVoice(&current, nil)
				engine.actualOutputs[0].OutputFilter = stage
				var stats mixing.Telemetry
				out := sampler.NewSampler(4, 2, 1, func(*output.PremixData) {})
				if direct {
					out.OnGenerate = nil
					out.Stereo = &mixing.StereoMixer{DisableBlockVoices: scalar, Telemetry: &stats}
				} else {
					out.Mixer().DisableBlockVoices = scalar
					out.Mixer().Telemetry = &stats
				}

				if err := engine.Render(out); err != nil {
					t.Fatal(err)
				}

				if (stats.VoiceBlocks.Count() == 0) != scalar {
					t.Fatalf("channels=%d direct=%v scalar=%v: unexpected block count %d",
						channels,
						direct,
						scalar,
						stats.VoiceBlocks.Count())
				}

				stage.channels = 0
				if direct {
					if !out.Stereo.Drain() {
						t.Fatal("missing tail")
					}

					left, right := out.Stereo.Frames[0][0], out.Stereo.Frames[0][1]
					if right == 0 || (channels == 1 && left != right) || (channels > 1 && left != 0) {
						t.Errorf("channels=%d scalar=%v: misrouted tail %v",
							channels,
							scalar,
							out.Stereo.Frames[0])
					}
				} else if drained, err := engine.DrainPremix(out); err != nil || !drained {
					t.Fatal(drained, err)
				}

				if stage.channels != channels {
					t.Errorf("direct=%v scalar=%v: tail used %d channels, want %d",
						direct,
						scalar,
						stage.channels,
						channels)
				}
			}
		}
	}
}

type workerVoice struct {
	tailLayoutVoice
	slot   int
	order  *[]int
	insert filter.Filter
}

func (current *workerVoice) CanRenderParallel() bool { return current.source.BlockChannels() > 0 }

func (current *workerVoice) VirtualSample() (int, filter.Filter) {
	return current.source.GetNumChannels(), current.insert
}

func (current *workerVoice) PrepareMonoVoice() (mixing.MonoSource, mixing.MonoStage, bool) {
	stage, ok := mixing.NewMonoStage(nil, 1, current.insert)
	return &current.source, stage, ok
}

func (current *workerVoice) Tick() error {
	*current.order = append(*current.order, current.slot)
	return nil
}

type workerErrorVoice struct {
	workerVoice
	setPosErr error
	tickErr   error
	commits   *[]int
}

func (current *workerErrorVoice) Tick() error {
	if err := current.workerVoice.Tick(); err != nil {
		return err
	}

	return current.tickErr
}

func (current *workerErrorVoice) SetPos(pos sampling.Pos) error {
	*current.commits = append(*current.commits, current.slot)
	if current.setPosErr != nil {
		return current.setPosErr
	}

	return current.errorRenderVoice.SetPos(pos)
}

func TestWorkerError(t *testing.T) {
	for _, config := range [][3]int{{0, 1, 1}, {2, 1, 1}, {1, 1, 0}, {1, math.MaxInt, 2}} {
		if pool, err := mixing.NewVoiceWorkers(config[0], config[1], config[2]); err == nil {
			pool.Close()
			t.Fatal("invalid worker settings accepted", config)
		}
	}

	pool, err := mixing.NewVoiceWorkers(2, 4, 256)
	if err != nil {
		t.Fatal(err)
	}

	defer pool.Close()
	engine := premixFixture(3)
	var order, commits []int
	var voices [4]workerErrorVoice
	for slot := range voices {
		current := &voices[slot]
		current.slot, current.order, current.commits = slot, &order, &commits
		current.source.Setup(component.SamplerSettings[stubPeriod, stubGV, stubGV]{
			Sample:    pcm.NewSample([]byte{1, 2, 3, 4}, 4, 1, pcm.SampleDataFormat8BitSigned),
			MixVolume: 1,
		})
		engine.voiceChannel(slot).StartVoice(current, nil)
	}

	out := sampler.NewSampler(256, 2, 1, nil)
	out.Stereo = &mixing.StereoMixer{Telemetry: &mixing.Telemetry{}}
	out.Workers = pool
	prepareErr := errors.New("invalid period")
	commitErr := errors.New("invalid cursor")
	tickErr := errors.New("invalid tick")
	for _, test := range []struct {
		name        string
		firstErr    error
		laterErr    error
		wantCommits []int
		wantJobs    uint64
	}{
		{"Prepare", prepareErr, nil, []int{0}, 1},
		{"SetPos", commitErr, nil, []int{0, 1}, 4},
		{"Tick", tickErr, nil, []int{0, 1}, 4},
		{"TickBeforePrepare", tickErr, prepareErr, []int{0, 1}, 2},
		{"SetPosBeforePrepare", commitErr, prepareErr, []int{0, 1}, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			order, commits = nil, nil
			switch test.firstErr {
			case commitErr:
				voices[1].setPosErr = commitErr
			case tickErr:
				voices[1].tickErr = tickErr
			default:
				voices[1].err = prepareErr
			}

			voices[2].err = test.laterErr
			before := out.Stereo.Telemetry.WorkerVoices
			err := engine.Render(out)
			voices[1].tickErr = nil
			voices[1].err, voices[1].setPosErr, voices[2].err = nil, nil, nil
			if err != test.firstErr || !slices.Equal(commits, test.wantCommits) || !slices.Equal(order, []int{0, 1}) || out.Stereo.Telemetry.WorkerVoices-before != test.wantJobs {
				t.Errorf("error=%v commits=%v ticks=%v jobs=%d",
					err,
					commits,
					order,
					out.Stereo.Telemetry.WorkerVoices-before)
			}

			for _, job := range pool.Jobs(256) {
				if job.Source != nil || job.Filter != nil || job.Stem != nil || job.Send != nil {
					t.Fatal("failed batch retained a voice or buffer")
				}
			}

			order, commits = nil, nil
			if err := engine.Render(out); err != nil || !slices.Equal(commits, []int{0, 1, 2, 3}) || !slices.Equal(order, commits) || out.Stereo.Telemetry.WorkerVoices-before != test.wantJobs+4 {
				t.Fatal("pool did not recover after the error", err, commits, order)
			}
		})
	}

	for _, test := range []struct {
		name   string
		insert filter.Filter
	}{
		{"Amiga", filter.NewAmigaLPF(48000)},
		{"Resonant", filter.NewITResonantFilter(0xb0, 0xa0, false, false)},
	} {
		t.Run("FilteredRetry"+test.name, func(t *testing.T) {
			test.insert.SetPlaybackRate(48000)
			test.insert.Filter(volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{0.75}})
			retry := func(workers *mixing.VoiceWorkers) []mixing.StereoFrame {
				t.Helper()
				out.Workers = workers
				for slot := range voices {
					voices[slot].pos = sampling.Pos{}
					voices[slot].insert = test.insert.Clone()
				}

				before := out.Stereo.Telemetry.BackgroundVoices
				voices[1].setPosErr = commitErr
				if err := engine.Render(out); err != commitErr {
					t.Fatal("unexpected cursor error", err)
				}

				voices[1].setPosErr = nil
				if workers != nil && out.Stereo.Telemetry.BackgroundVoices-before != 2 {
					t.Fatal("expected both later filtered voices on a helper before the commit error")
				}

				if err := engine.Render(out); err != nil {
					t.Fatal(err)
				}

				return slices.Clone(out.Stereo.Frames)
			}

			want, got := retry(nil), retry(pool)
			if !slices.Equal(got, want) {
				t.Fatalf("filtered retry differs: got %v, want %v",
					got,
					want)
			}
		})
	}
}

func TestWorkerReuse(t *testing.T) {
	const frames = 257
	pool, err := mixing.NewVoiceWorkers(2, 6, frames)
	if err != nil {
		t.Fatal(err)
	}

	defer pool.Close()
	pool.SetPlaybackQueue(func() int64 { return 0 })
	engine := premixFixture(5)
	engine.ms.PeriodConverter = budgetPeriod{}
	order := make([]int, 0, engine.VoiceSlots())
	for slot, channels := range []int{1, 2, 4, 1, 2, 4} {
		current := &workerVoice{slot: slot, order: &order}
		switch slot {
		case 0:
			current.insert = filter.NewAmigaLPF(48000)
		case 3:
			current.insert = filter.NewITResonantFilter(0xb0, 0xa0, false, false)
			current.insert.SetPlaybackRate(48000)
		}

		current.source.Setup(component.SamplerSettings[stubPeriod, stubGV, stubGV]{
			Sample:    pcm.NewSample([]byte{1, 2, 3, 4}, 4/channels, channels, pcm.SampleDataFormat8BitSigned),
			MixVolume: 1,
		})
		engine.voiceChannel(slot).StartVoice(current, nil)
	}

	var stats mixing.Telemetry
	out := sampler.NewSampler(frames, 2, 0.5, nil)
	out.Workers = pool
	out.ReusePremix = true
	out.Mixer().Telemetry = &stats
	renderTick := func() {
		order = order[:0]
		if err := engine.Render(out); err != nil {
			t.Fatal(err)
		}

		if !slices.Equal(order, []int{0, 1, 2, 3, 4, 5}) {
			t.Fatal("tick order changed", order)
		}
	}

	for _, direct := range []bool{false, true} {
		if direct {
			out.Stereo = &mixing.StereoMixer{Telemetry: &stats}
		}

		renderTick()
		before := stats.WorkerVoices
		background := stats.BackgroundVoices
		if allocs := testing.AllocsPerRun(100, renderTick); allocs != 0 {
			t.Fatalf("direct=%v: %g allocations per warmed render",
				direct,
				allocs)
		}

		if stats.WorkerVoices-before != 101*6 || stats.BackgroundVoices-background != 101*3 {
			t.Fatal("expected six jobs per tick, three on the helper, including warm-up")
		}
	}

	shared := filter.NewAmigaLPF(frames)
	engine.voiceChannel(1).OutputFilter = shared
	engine.voiceChannel(4).PluginFilter = shared
	hardware := &stubHardwareSynth{}
	engine.hardwareSynths = []hardwareSynth{hardware}
	before := stats.WorkerVoices
	renderTick()
	if stats.WorkerVoices-before != 4 || hardware.called != 1 {
		t.Fatal("shared filters or hardware reached workers")
	}

	before = stats.WorkerVoices
	out.Stereo.DisableBlockVoices = true
	renderTick()
	out.Stereo.DisableBlockVoices = false
	out.SampleRate = frames + 1
	renderTick()
	out.SampleRate = frames
	var routes []int
	out.Stereo.Route = func(slot int, matrix mixing.StereoMatrix) mixing.StereoMatrix {
		routes = append(routes, slot)
		return matrix
	}

	renderTick()
	if !slices.Equal(routes, order) {
		t.Fatal("route callback order changed", routes)
	}

	out.Stereo.Route = nil
	pool.Close()
	renderTick()
	if stats.WorkerVoices != before || hardware.called != 5 {
		t.Fatal("expected serial fallback and one hardware call per tick")
	}
}

func TestVoicePremixEnd(t *testing.T) {
	for _, reuse := range []bool{false, true} {
		engine := premixFixture(1)
		current := &budgetVoice{level: 1}
		engine.actualOutputs[0].StartVoice(current, nil)
		stage := &tailFilter{AmigaLPF: filter.NewAmigaLPF(48000), frames: 6}
		engine.actualOutputs[0].PluginFilter = stage
		synth := &stubHardwareSynth{}
		engine.hardwareSynths = []hardwareSynth{synth}
		var gain volume.Volume
		calls := 0
		out := sampler.NewSampler(4, 2, 1, func(data *output.PremixData) {
			if calls == 0 {
				gain = data.MixerVolume
			} else if data.Userdata != nil || data.MixerVolume != gain || data.SamplesLen != 6-2*calls ||
				len(data.Data[0]) != 2 || len(data.Data[0][0].Data) != data.SamplesLen || data.Data[0][0].Data[0].Get(0) == 0 {
				t.Fatalf("bad tail callback %d: %+v",
					calls,
					data)
			}

			calls++
		})
		out.ReusePremix = reuse
		if err := engine.Render(out); err != nil {
			t.Fatal(err)
		}

		for _, want := range []bool{true, true, false} {
			if got, err := engine.DrainPremix(out); err != nil || got != want {
				t.Fatal(got, err)
			}
		}

		if calls != 3 || current.ticks != 1 || stage.calls != 10 || synth.called != 1 {
			t.Fatal(calls, current.ticks, stage.calls, synth.called)
		}
	}
}

type singleTick struct {
	MachineTicker
	calls int
}

func (source *singleTick) Tick(out *sampler.Sampler) error {
	source.calls++
	if source.calls > 1 {
		return song.ErrStopSong
	}

	return source.Render(out)
}

func TestPullVoiceAndBusTails(t *testing.T) {
	engine := premixFixture(0)
	current := &budgetVoice{level: 1}
	engine.actualOutputs[0].StartVoice(current, nil)
	stage := &tailFilter{AmigaLPF: filter.NewAmigaLPF(48000), frames: 6}
	engine.actualOutputs[0].PluginFilter = stage
	graph, err := mixing.NewBusGraph([]mixing.Bus{{
		Kind: mixing.MasterBus, Channels: 2, Effects: []mixing.BusEffect{mixing.Delay(2, 1, 0)},
	}}, 32)
	if err != nil {
		t.Fatal(err)
	}

	out := sampler.NewSampler(4, 2, 0.5, nil)
	out.Stereo = &mixing.StereoMixer{Graph: graph}
	source := &singleTick{MachineTicker: engine}
	player, err := pull.New(source, out)
	if err != nil {
		t.Fatal(err)
	}

	var frames [15]mixing.StereoFrame
	if count, err := player.Render(frames[:5]); err != nil || count != 5 {
		t.Fatal(count, err)
	}

	if count, err := player.Render(frames[5:]); err != song.ErrStopSong || count != 7 {
		t.Fatal(count, err)
	}

	for index, sample := range frames {
		var want mixing.StereoFrame
		if index >= 2 && index < 12 {
			want = frames[2]
		}

		if sample != want || frames[2] == (mixing.StereoFrame{}) {
			t.Fatal(index, sample, want)
		}
	}

	if source.calls != 2 || current.ticks != 1 || current.samples != 4 || stage.calls != 10 || out.Stereo.Drain() {
		t.Fatal("unexpected tracker, sample or effect advancement")
	}
}

func TestVoiceBudgetStateful(t *testing.T) {
	for _, fade := range []int{0, 8} {
		engine := premixFixture(1)
		if err := engine.pool.prepare(2, settings.VoiceBudget{MaxPhysical: 1, HoldTicks: 1, ResetAndFadeFrames: fade}); err != nil {
			t.Fatal(err)
		}

		front, past := &budgetVoice{level: 0.25}, &budgetVoice{level: 1}
		engine.actualOutputs[0].StartVoice(front, nil)
		engine.virtualOutputs[0].StartVoice(past, nil)
		stage := &resetFilter{AmigaLPF: filter.NewAmigaLPF(48000)}
		engine.virtualOutputs[0].PluginFilter = stage
		out := sampler.NewSampler(4, 2, 1, nil)
		out.Stereo = &mixing.StereoMixer{}
		if err := engine.Render(out); err != nil {
			t.Fatal(err)
		}

		full := out.Stereo.Frames[0][0]
		if fade == 0 {
			if stage.resets != 0 || past.samples != 4 || front.samples != 0 {
				t.Fatal("exact filter continuity not preserved")
			}

			continue
		}

		if stage.resets != 1 || past.samples != 0 || front.samples != 4 || full == 0 {
			t.Fatal("expected explicit filter reset on demotion")
		}

		for tick := range 2 {
			if err := engine.Render(out); err != nil {
				t.Fatal(err)
			}

			for frame, sample := range out.Stereo.Frames {
				want := full * volume.Volume(tick*4+frame+1) / 8
				if math.Abs(float64(sample[0]-want)) > 1e-6 {
					t.Fatal(tick, frame, sample, want)
				}
			}
		}
	}
}
