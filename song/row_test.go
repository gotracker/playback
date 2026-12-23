package song

import (
	"errors"
	"testing"

	"github.com/gotracker/playback/index"
)

type stubRow[T Volume] struct{ n int }

func (s stubRow[T]) Len() int { return s.n }
func (s stubRow[T]) ForEach(fn func(ch index.Channel, d ChannelData[T]) (bool, error)) error {
	for i := 0; i < s.n; i++ {
		if cont, err := fn(index.Channel(i), nil); !cont || err != nil {
			return err
		}
	}

	return nil
}

func TestGetRowNumChannels(t *testing.T) {
	if GetRowNumChannels(stubRow[testVol]{n: 3}) != 3 {
		t.Fatal("expected 3 channels")
	}
	if GetRowNumChannels(struct{}{}) != 0 {
		t.Fatal("expected 0 for unknown type")
	}
}

func TestForEachRowChannel(t *testing.T) {
	row := stubRow[testVol]{n: 3}
	for _, test := range []struct {
		name   string
		cont   bool
		err    error
		visits int
	}{
		{"continue", true, nil, 3},
		{"stop", false, nil, 1},
		{"error", true, errors.New("row error"), 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			visits := 0
			err := ForEachRowChannel(row, func(ch index.Channel, data ChannelData[testVol]) (bool, error) {
				if int(ch) != visits {
					t.Fatalf("channel %d, want %d", ch, visits)
				}

				visits++
				return test.cont, test.err
			})
			if visits != test.visits || err != test.err {
				t.Fatalf("got %d visits, %v; want %d, %v",
					visits,
					err,
					test.visits,
					test.err)
			}
		})
	}
}
