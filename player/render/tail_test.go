package render

import (
	"testing"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/period"
)

type decayFilter struct {
	previous volume.Matrix
}

func (*decayFilter) SetPlaybackRate(frequency.Frequency) {}
func (*decayFilter) UpdateEnv(uint8)                     {}
func (stage decayFilter) Clone() filter.Filter           { return &stage }

func (stage *decayFilter) Filter(input volume.Matrix) volume.Matrix {
	for lane := range input.Channels {
		input.Set(lane, input.Get(lane)+stage.previous.Get(lane)*0.875)
	}

	stage.previous = input
	return input
}

func TestSampleEndFilterDecay(t *testing.T) {
	for _, split := range []int{0, 1, 3} {
		stage := &decayFilter{}
		current := Channel[period.Amiga]{GlobalVolume: 1, OutputFilter: stage}
		current.tail = voiceTail{remaining: 8, output: stage, gain: 1}
		current.PrepareSampleEnd(1, panning.CenterAhead)
		last := volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, -0.5}}
		if got := current.ApplyFilter(last); got != last {
			t.Fatalf("last frame %v, want %v", got, last)
		}

		residual, correction := last, last.Apply(0.125)
		for frame := range 6 {
			silent := volume.Matrix{Channels: 2}
			var got volume.Matrix
			if frame < split {
				got = current.ApplyFilter(silent)
			} else {
				got = current.tail.ApplyFilter(silent)
			}

			residual = residual.Apply(0.875)
			correction = correction.Apply(255.0 / 256)
			for lane := range 2 {
				if want := residual.Get(lane) + correction.Get(lane); got.Get(lane) != want {
					t.Fatalf("split %d frame %d lane %d: got %v, want %v",
						split,
						frame,
						lane,
						got.Get(lane),
						want)
				}
			}
		}
	}
}

func TestTransferStereoOffset(t *testing.T) {
	current := Channel[period.Amiga]{GlobalVolume: 1}
	current.tail.stereoGain = true
	current.tail.gainRamp.Prepare(44100, 128, false, 1, 1, panning.CenterAhead, panning.Compatible)
	current.PrepareSampleEnd(1, panning.CenterAhead)
	current.ApplyFilter(volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, -0.5}})
	current.ApplyFilter(volume.Matrix{Channels: 2})
	levels := current.tail.gainRamp.Target()
	want := mixing.StereoFrame{levels[0] * 255 / 256, -levels[1] * 255 / 512}
	if got := current.TakeStereoOffset(); got != want || got == (mixing.StereoFrame{}) {
		t.Fatalf("transferred %v, want %v",
			got,
			want)
	}

	if current.TailFrames() != 0 || current.TakeStereoOffset() != (mixing.StereoFrame{}) {
		t.Fatal("transferred tail still attached to the next note")
	}
}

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
