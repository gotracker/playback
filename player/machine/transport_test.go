package machine

import (
	"math"
	"testing"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/output"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/plugin"
	"github.com/gotracker/playback/song"
)

type recordingProcessor struct {
	plugin.Processor
	blocks   []plugin.Transport
	contexts []plugin.Context
}

func (rec *recordingProcessor) SetTransport(pos plugin.Transport) {
	rec.blocks = append(rec.blocks, pos)
}

func (rec *recordingProcessor) Process(input, output []mixing.StereoFrame, context plugin.Context) {
	rec.contexts = append(rec.contexts, context)
	rec.Processor.Process(input, output, context)
}

func TestTransportProcessorTempo(t *testing.T) {
	engine := premixFixture(0)
	engine.actualOutputs = nil
	engine.bpm = 125
	host := &impulseHost{}
	recorder := &recordingProcessor{Processor: host}
	engine.echoes.slots = []*echoSlot{nil, {processor: recorder}}
	out := sampler.NewSampler(8000, 2, 1, func(*output.PremixData) {})

	for _, test := range []struct {
		tempo float64
		bpm   int
	}{
		{138, 138},
		{113.75, 114},
		{0, 125},
	} {
		engine.FollowTempo(test.tempo)
		if err := engine.Render(out); err != nil {
			t.Fatal(err)
		}

		context := recorder.contexts[len(recorder.contexts)-1]
		position := recorder.blocks[len(recorder.blocks)-1]
		if context.BPM != test.bpm || context.ExternalBPM != test.tempo || engine.bpm != 125 ||
			position.Draining || test.tempo != 0 && position.Tempo != test.tempo {
			t.Errorf("following %g: processor %+v, song BPM %d, transport %+v",
				test.tempo,
				context,
				engine.bpm,
				position)
		}

		if test.tempo != 0 {
			residual := engine.echoes.timeline.residual
			host.delay = host.frame + 2
			if drained, err := engine.DrainPremix(out); err != nil || !drained {
				t.Fatal(drained, err)
			}

			if got := engine.echoes.timeline.residual; got != residual {
				t.Errorf("drain advanced frame remainder from %g to %g",
					residual,
					got)
			}
		}
	}
}

func TestTransportDrain(t *testing.T) {
	for _, stereo := range []bool{false, true} {
		engine := premixFixture(0)
		engine.actualOutputs = nil
		recorder := &recordingProcessor{Processor: &impulseHost{delay: 9}}
		engine.echoes.slots = []*echoSlot{nil, {processor: recorder}}
		out := sampler.NewSampler(4, 2, 1, func(*output.PremixData) {})
		if stereo {
			out.OnGenerate = nil
			out.Stereo = &mixing.StereoMixer{}
		}

		if err := engine.Render(out); err != nil {
			t.Fatal(err)
		}

		for _, want := range []bool{true, true, false} {
			var drained bool
			if stereo {
				drained = out.Stereo.Drain()
			} else {
				var err error
				drained, err = engine.DrainPremix(out)
				if err != nil {
					t.Fatal(err)
				}
			}

			if drained != want {
				t.Fatalf("stereo %t: drained %t, want %t",
					stereo,
					drained,
					want)
			}
		}

		if len(recorder.blocks) != 3 || len(recorder.contexts) != 3 {
			t.Fatalf("stereo %t: blocks %v, contexts %v",
				stereo,
				recorder.blocks,
				recorder.contexts)
		}

		for index, frames := range []int{4, 4, 2} {
			position := recorder.blocks[index]
			if position.Draining != (index > 0) || position.Frames != frames || position.Frame != int64(index*4) ||
				position.Tempo != 2.5 || math.Abs(position.PPQ-float64(index)/24) > 1e-12 || recorder.contexts[index].TickFrames != 4 {
				t.Errorf("stereo %t, block %d: position %+v, context %+v",
					stereo,
					index,
					position,
					recorder.contexts[index])
			}
		}

		if position := engine.echoes.timeline.position; position.Frame != 10 || math.Abs(position.PPQ-10.0/96) > 1e-12 {
			t.Errorf("stereo %t: wrong final position %+v",
				stereo,
				position)
		}
	}
}

func TestTransportTimeline(t *testing.T) {
	player := machine[stubPeriod, stubGV, stubGV, stubGV, stubPan]{globals: globals[stubGV]{tempo: 2}, songData: seqSongData{pat: song.Pattern{song.Row(0), song.Row(1), song.Row(2), song.Row(3)}}}
	recorder := &recordingProcessor{}
	player.echoes.slots = []*echoSlot{{processor: recorder}}
	player.us.Transport.QueuedFrames = func() int64 { return 20 }
	player.us.Transport.RowsPerMeasure = 12
	if err := initTick(&player.ticker, &player, tickerSettings{InitialRow: 3, SongLoopCount: -1}); err != nil {
		t.Fatal(err)
	}

	player.RowRepeat(1)
	for tick, ppq := range []float64{0.75, 0.8125, 0.875, 0.9375, 3} {
		if err := player.Advance(); err != nil {
			t.Fatal(err)
		}

		player.publishTick(3000, 48000)
		pos := recorder.blocks[tick]
		if pos.Frame != int64(3000*tick) || pos.AudibleFrame != pos.Frame-20 || pos.Tempo != 120 || pos.PPQ != ppq || pos.Numerator != 3 || pos.Denominator != 4 || !pos.Playing || (tick == 0) != (pos.Transition == plugin.Start) {
			t.Fatalf("tick %d: %+v",
				tick,
				pos)
		}
	}

	if err := player.SeekBeat(0.5); err != nil {
		t.Fatal(err)
	}

	if err := player.Advance(); err != nil {
		t.Fatal(err)
	}

	player.publishTick(1000, 24000)
	if pos := recorder.blocks[6]; !pos.Playing || pos.Transition != plugin.Seek || pos.PPQ != 0.5 || pos.Tempo != 180 || pos.Frame != 15000 || pos.AudibleFrame != 14980 || player.GetPosition().Row != 2 {
		t.Fatalf("seek: %+v",
			pos)
	}

	player.us.Transport.LegacyPPQ = true
	player.NotifyTransport(plugin.Pause)
	player.NotifyTransport(plugin.Resume)
	player.publishTick(2000, 24000)
	if pos := recorder.blocks[8]; pos.Transition != plugin.Resume || pos.PPQ != 1 || pos.Tempo != 90 {
		t.Fatalf("legacy: %+v",
			pos)
	}

	player.FollowTempo(138)
	player.publishTick(2000, 24000)
	if pos := recorder.blocks[9]; pos.Tempo != 138 || player.tempo != 2 {
		t.Fatal("song tempo overrode follower or speed changed", pos)
	}

	player.FollowTempo(0)

	player.NotifyTransport(plugin.End)
	player.Close()
	player.Close()
	if len(recorder.blocks) != 11 || recorder.blocks[10].Playing || recorder.blocks[10].Transition != plugin.End {
		t.Fatal(recorder.blocks)
	}
}
