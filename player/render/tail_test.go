package render

import (
	"testing"

	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/period"
)

func TestChannelSampleEnd(t *testing.T) {
	current := Channel[period.Amiga]{GlobalVolume: 0.5}
	last := volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, -0.5}}
	silent := volume.Matrix{Channels: 2}
	current.PrepareSampleEnd(2, panning.CenterAhead)
	current.ApplyFilter(silent)
	want := last.Apply(0.5)
	if got := current.ApplyFilter(last); got != want || current.TailFrames() == 0 {
		t.Fatalf("last frame %v tail %d",
			got,
			current.TailFrames())
	}

	for frame := range 128 {
		want = want.Apply(255.0 / 256)
		var got volume.Matrix
		if frame < 19 {
			got = current.ApplyFilter(silent)
		} else {
			got = current.tail.ApplyFilter(silent)
		}

		if got != want {
			t.Fatalf("frame %d got %v want %v",
				frame,
				got,
				want)
		}
	}

	current.BeginNote()
	if current.TailFrames() != 0 || current.ApplyFilter(silent) != silent {
		t.Fatal("new note inherited the prior offset")
	}
}
