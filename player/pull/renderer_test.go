package pull_test

import (
	"errors"
	"io"
	"testing"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/player/pull"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"
)

type sequence struct {
	sizes []int
	ticks int
	frame int
	end   error
}

func numbered(frame int) mixing.StereoFrame {
	value := volume.Volume(frame + 1)
	return mixing.StereoFrame{value, -value}
}

func (src *sequence) Tick(out *sampler.Sampler) error {
	index := src.ticks
	src.ticks++
	if index == len(src.sizes) {
		if src.end != nil {
			return src.end
		}
		return song.ErrStopSong
	}

	out.Stereo.Begin(src.sizes[index], out.StereoSeparation)
	for idx := range out.Stereo.Frames {
		out.Stereo.Frames[idx] = numbered(src.frame)
		src.frame++
	}

	return nil
}

func stereo() *sampler.Sampler {
	out := sampler.NewSampler(48000, 2, 1, nil)
	out.Stereo = &mixing.StereoMixer{}
	return out
}

func renderer(tb testing.TB, src pull.Ticker) *pull.Renderer {
	tb.Helper()
	renderer, err := pull.New(src, stereo())
	if err != nil {
		tb.Fatal(err)
	}

	return renderer
}

func TestRender(t *testing.T) {
	src := &sequence{sizes: []int{5, 1, 9, 2}}
	player := renderer(t, src)
	position := 0
	for _, request := range []struct{ size, ticks int }{
		{0, 0},
		{1, 1},
		{4, 1},
		{8, 3},
		{9, 5},
		{3, 5},
	} {
		dst := make([]mixing.StereoFrame, request.size)
		for idx := range dst {
			dst[idx] = numbered(1000)
		}

		count, err := player.Render(dst)
		want := min(17-position, len(dst))
		if count != want || src.ticks != request.ticks || (want == len(dst) && err != nil) || (want < len(dst) && !errors.Is(err, song.ErrStopSong)) {
			t.Fatalf("request %+v: got %d frames, %d ticks, %v",
				request,
				count,
				src.ticks,
				err)
		}

		for idx, frame := range dst {
			var expected mixing.StereoFrame
			if idx < want {
				expected = numbered(position + idx)
			}
			if frame != expected {
				t.Fatalf("frame %d: got %v, want %v",
					position+idx,
					frame,
					expected)
			}
		}

		position += count
	}
}

type graphSequence struct{ sequence }

func (src *graphSequence) Tick(out *sampler.Sampler) error {
	if err := src.sequence.Tick(out); err != nil {
		return err
	}

	out.Stereo.ApplyMaster(0.5)
	return nil
}

func TestPullBusTail(t *testing.T) {
	failure := errors.New("source failed")
	for _, terminal := range []error{song.ErrStopSong, failure} {
		graph, err := mixing.NewBusGraph([]mixing.Bus{{
			Kind: mixing.MasterBus, Channels: 2, Effects: []mixing.BusEffect{mixing.Delay(4, 2, 0.5)},
		}}, 128)
		if err != nil {
			t.Fatal(err)
		}

		src := &graphSequence{sequence{sizes: []int{3}, end: terminal}}
		out := stereo()
		out.Stereo.Graph = graph
		player, err := pull.New(src, out)
		if err != nil {
			t.Fatal(err)
		}

		ring, err := pull.NewBuffer(player, 5)
		if err != nil {
			t.Fatal(err)
		}

		want := []mixing.StereoFrame{{}, {}, {}}
		if terminal == song.ErrStopSong {
			want = append(want, []mixing.StereoFrame{{}, {0.5, -0.5}, {1, -1}, {1.5, -1.5}, {}, {0.25, -0.25}, {0.5, -0.5}, {0.75, -0.75}}...)
		}

		position := 0
		for {
			_, fillErr := ring.Fill(5 - ring.Buffered())
			if fillErr != nil && fillErr != terminal {
				t.Fatal(fillErr)
			}

			var dst [2]mixing.StereoFrame
			count, readErr := ring.Read(dst[:])
			for _, frame := range dst[:count] {
				if position >= len(want) || frame != want[position] {
					t.Fatalf("unexpected frame %d: %v",
						position,
						frame)
				}

				position++
			}

			if readErr == terminal {
				break
			}

			if readErr != nil || count == 0 {
				t.Fatal(count, readErr)
			}
		}

		if position != len(want) || src.ticks != 2 || player.Frame() != uint64(position) || cap(out.Stereo.Frames) != 3 {
			t.Fatal(position, src.ticks, player.Frame(), cap(out.Stereo.Frames))
		}
	}
}

func TestNoProgress(t *testing.T) {
	player := renderer(t, &sequence{sizes: []int{0}})
	if count, err := player.Render(make([]mixing.StereoFrame, 1)); count != 0 || err != io.ErrNoProgress {
		t.Fatalf("empty tick: %d, %v",
			count,
			err)
	}
}
