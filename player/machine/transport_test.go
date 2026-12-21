package machine

import (
	"testing"

	"github.com/gotracker/playback/plugin"
	"github.com/gotracker/playback/song"
)

type recordingProcessor struct {
	plugin.Processor
	blocks []plugin.Transport
}

func (rec *recordingProcessor) SetTransport(pos plugin.Transport) {
	rec.blocks = append(rec.blocks, pos)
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
