package mixing

import (
	"slices"
	"testing"

	"github.com/gotracker/playback/mixing/volume"
)

func TestSpeakerMatrixMixedWidths(t *testing.T) {
	for _, test := range []struct {
		widths []int
		cards  [][]StereoFrame
		want   []volume.Volume
	}{
		{[]int{1, 2}, [][]StereoFrame{{{1, 1}}, {{0.25, 0.5}}}, []volume.Volume{0.25, 0.5, 1, 0, 0.125, 0.25}},
		{[]int{1, 2, 1}, [][]StereoFrame{{{1, 1}}, {{0.25, 0.5}}, {{0, 0}}}, []volume.Volume{1, 0, 0.5, 0, 0.25, 0.5}},
		{[]int{2, 2, 1, 1}, [][]StereoFrame{{{1, 0}}, {{0, 1}}, {{0.25, 0.25}}, {{0.5, 0.5}}}, []volume.Volume{1, 0, 0.5, 0, 0, 1, 0.25, 0.5}},
	} {
		matrix, err := NewSpeakerMatrix(test.widths, len(test.want), 48000, false, false)
		if err != nil {
			t.Fatal(err)
		}

		if got := matrix.Mix(test.cards, 1); !slices.Equal(got, test.want) {
			t.Fatalf("widths %v: %v, want %v",
				test.widths,
				got,
				test.want)
		}
	}
}

func TestSpeakerMatrixSeparation(t *testing.T) {
	matrix, err := NewSpeakerMatrix([]int{1, 1, 1, 1}, 8, 48000, false, false)
	if err != nil {
		t.Fatal(err)
	}

	cards := [][]StereoFrame{{{1, 1}}, {{0, 0}}, {{0, 0}}, {{0.5, 0.5}}}
	want := []volume.Volume{0.5, 0.5, 0.5, 0, 0.25, 0.25, 0.375, 0.375}
	if got := matrix.MixSeparated(cards, 1, 0); !slices.Equal(got, want) {
		t.Fatalf("collapsed pairs: %v, want %v",
			got,
			want)
	}
}

func TestSpeakerMatrix(t *testing.T) {
	cards := [][]StereoFrame{{{1, 0}}, {{0, 1}}}
	for channels, want := range map[int][]volume.Volume{
		1: {0.5},
		2: {0.5, 0.5},
		4: {1, 0, 0, 1},
		6: {1, 0, 0.5, 0, 0, 1},
		8: {1, 0, 0.5, 0, 0, 1, 0.5, 0.5},
	} {
		matrix, err := NewSpeakerMatrix([]int{2, 2}, channels, 48000, false, false)
		if err != nil {
			t.Fatal(err)
		}

		if got := matrix.Mix(cards, 1); !slices.Equal(got, want) {
			t.Fatalf("%d speakers: %v",
				channels,
				got)
		}

		if testing.AllocsPerRun(100, func() { matrix.Mix(cards, 1) }) != 0 {
			t.Fatal("reused matrix allocated")
		}
	}

	matrix, err := NewSpeakerMatrix([]int{2, 2}, 6, 48000, false, true)
	if err != nil {
		t.Fatal(err)
	}

	first := matrix.Mix(cards, 1)[3]
	if first <= 0 || first >= 0.5 || matrix.Mix(cards, 1)[3] <= first {
		t.Fatal("bass filter did not retain history")
	}
}
