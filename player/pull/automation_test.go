package pull_test

import (
	"math"
	"testing"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/player/pull"
)

func TestAutomation(t *testing.T) {
	for _, requests := range [][]int{{260}, {1, 126, 1, 2, 127, 3}} {
		src := &sequence{sizes: []int{129, 131}}
		player := renderer(t, src)
		for _, command := range []pull.Command{
			{Frame: 132, Parameter: pull.Gain, Value: 1, RampFrames: 2},
			{Frame: 127, Parameter: pull.Gain, Value: 0, RampFrames: 4},
			{Frame: 128, Parameter: pull.Balance, Value: -1},
			{Frame: 128, Parameter: pull.Balance, Value: 1},
			{Frame: 129, Parameter: pull.Balance, Value: -1, RampFrames: 2},
			{Frame: 135, Parameter: pull.Balance, Value: 0},
			{Frame: 259, Parameter: pull.Gain, Value: 0},
		} {
			if err := player.Schedule(command); err != nil {
				t.Fatal(err)
			}
		}

		var frames [260]mixing.StereoFrame
		start := 0
		for _, size := range requests {
			count, err := player.Render(frames[start : start+size])
			start += size
			if count != size || err != nil || player.Frame() != uint64(start) {
				t.Fatalf("request %d: got %d, %v at %d",
					size,
					count,
					err,
					player.Frame())
			}
		}

		if src.ticks != 2 {
			t.Fatalf("automation advanced %d ticks",
				src.ticks)
		}

		for idx, frame := range frames {
			want := numbered(idx)
			switch idx {
			case 127:
				want = mixing.StereoFrame{96, -96}
			case 128:
				want = mixing.StereoFrame{0, -64.5}
			case 129:
				want = mixing.StereoFrame{32.5, -32.5}
			case 130, 131, 259:
				want = mixing.StereoFrame{}
			case 132:
				want = mixing.StereoFrame{66.5, 0}
			case 133, 134:
				want[1] = 0
			}

			if frame != want {
				t.Fatalf("requests %v frame %d: got %v, want %v",
					requests,
					idx,
					frame,
					want)
			}
		}
	}
}

func TestBalanceAtMaxGain(t *testing.T) {
	const gain = math.MaxFloat32
	for _, test := range []struct {
		balance float32
		input   mixing.StereoFrame
		want    mixing.StereoFrame
	}{
		{1, mixing.StereoFrame{2, 1}, mixing.StereoFrame{0, gain}},
		{-1, mixing.StereoFrame{1, 2}, mixing.StereoFrame{gain, 0}},
		{0.5, mixing.StereoFrame{2, 1}, mixing.StereoFrame{gain, gain}},
		{-0.5, mixing.StereoFrame{1, 2}, mixing.StereoFrame{gain, gain}},
	} {
		player := renderer(t, repeatedTick{test.input})
		if err := player.Schedule(pull.Command{Parameter: pull.Gain, Value: gain}); err != nil {
			t.Fatal(err)
		}

		if err := player.Schedule(pull.Command{Parameter: pull.Balance, Value: test.balance}); err != nil {
			t.Fatal(err)
		}

		var dst [1]mixing.StereoFrame
		if count, err := player.Render(dst[:]); count != 1 || err != nil {
			t.Fatal(count, err)
		}

		if dst[0] != test.want {
			t.Errorf("balance %g: got %v, want %v", test.balance, dst[0], test.want)
		}
	}
}

func TestRampRetarget(t *testing.T) {
	player := renderer(t, repeatedTick{{1, 1}, {1, 1}})
	if err := player.Schedule(pull.Command{Value: 0, RampFrames: 4}); err != nil {
		t.Fatal(err)
	}

	if err := player.Schedule(pull.Command{Frame: 2, Value: 1, RampFrames: 2}); err != nil {
		t.Fatal(err)
	}

	var frames [5]mixing.StereoFrame
	if count, err := player.Render(frames[:]); count != len(frames) || err != nil {
		t.Fatal(count, err)
	}

	for idx, gain := range []volume.Volume{.75, .5, .75, 1, 1} {
		if frames[idx] != (mixing.StereoFrame{gain, gain}) {
			t.Fatalf("frame %d: %v, want %g",
				idx,
				frames[idx],
				gain)
		}
	}
}

func TestConcurrentSchedule(t *testing.T) {
	player := renderer(t, repeatedTick{{1, 1}})
	results := make(chan error, pull.CommandCapacity)
	for idx := range pull.CommandCapacity {
		go func() {
			results <- player.Schedule(pull.Command{Frame: uint64(idx), Value: float32(idx)})
		}()
	}

	for range pull.CommandCapacity {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}

	var frames [pull.CommandCapacity]mixing.StereoFrame
	if count, err := player.Render(frames[:]); count != len(frames) || err != nil {
		t.Fatal(count, err)
	}

	for idx, frame := range frames {
		if frame != (mixing.StereoFrame{volume.Volume(idx), volume.Volume(idx)}) {
			t.Fatalf("frame %d: %v",
				idx,
				frame)
		}
	}
}

func TestCommandCapacity(t *testing.T) {
	player := renderer(t, &sequence{sizes: []int{4}})
	for _, bad := range []pull.Command{
		{Parameter: 10},
		{Value: -1},
		{Value: float32(math.Inf(1))},
		{Parameter: pull.Balance, Value: 2},
		{Value: float32(math.NaN())},
	} {
		if err := player.Schedule(bad); err != pull.ErrInvalidCommand {
			t.Fatalf("accepted %+v: %v",
				bad,
				err)
		}
	}

	for idx := range pull.CommandCapacity {
		if err := player.Schedule(pull.Command{Frame: 1, Value: float32(idx)}); err != nil {
			t.Fatal(err)
		}
	}

	var dst [1]mixing.StereoFrame
	if _, err := player.Render(dst[:]); err != nil || dst[0] != numbered(0) {
		t.Fatal(dst, err)
	}

	if err := player.Schedule(pull.Command{}); err != pull.ErrQueueFull {
		t.Fatalf("pending commands lost capacity: %v",
			err)
	}

	last := volume.Volume(2 * (pull.CommandCapacity - 1))
	if _, err := player.Render(dst[:]); err != nil || dst[0] != (mixing.StereoFrame{last, -last}) {
		t.Fatal(dst, err)
	}

	if err := player.Schedule(pull.Command{Frame: 0, Value: 0}); err != nil {
		t.Fatal(err)
	}

	if _, err := player.Render(dst[:]); err != nil || dst[0] != (mixing.StereoFrame{}) {
		t.Fatal(dst, err)
	}
}
