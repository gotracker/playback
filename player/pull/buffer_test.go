package pull_test

import (
	"errors"
	"runtime"
	"testing"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/player/pull"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"
)

func buffered(tb testing.TB, src pull.Ticker, capacity int) *pull.Buffer {
	tb.Helper()
	buffer, err := pull.NewBuffer(renderer(tb, src), capacity)
	if err != nil {
		tb.Fatal(err)
	}

	return buffer
}

func TestBuffer(t *testing.T) {
	src := &sequence{sizes: []int{8, 2, 3}}
	buffer := buffered(t, src, 5)
	position := 0
	read := func(size, want int, expected error) {
		t.Helper()
		dst := make([]mixing.StereoFrame, size)
		for idx := range dst {
			dst[idx] = numbered(99)
		}

		count, err := buffer.Read(dst)
		if count != want || !errors.Is(err, expected) {
			t.Fatalf("read %d: got %d, %v; want %d, %v",
				size,
				count,
				err,
				want,
				expected)
		}

		for idx, frame := range dst {
			var sample mixing.StereoFrame
			if idx < count {
				sample = numbered(position + idx)
			}

			if frame != sample {
				t.Fatalf("frame %d: got %v, want %v",
					position+idx,
					frame,
					sample)
			}
		}

		position += count
	}

	fill := func(size, want int, expected error) {
		t.Helper()
		before := buffer.Buffered()
		count, err := buffer.Fill(size)
		if count != want || !errors.Is(err, expected) || buffer.Buffered() != before+want {
			t.Fatalf("fill %d: got %d, %v, buffered %d",
				size,
				count,
				err,
				buffer.Buffered())
		}
	}

	read(0, 0, nil)
	read(2, 0, pull.ErrUnderrun)
	fill(0, 0, nil)
	fill(6, 0, pull.ErrOverflow)
	if src.ticks != 0 {
		t.Fatal("empty reads or rejected writes advanced playback")
	}

	fill(4, 4, nil)
	fill(2, 0, pull.ErrOverflow)
	read(3, 3, nil)
	fill(4, 4, nil)
	read(7, 5, pull.ErrUnderrun)
	fill(3, 3, nil)
	read(2, 2, nil)
	fill(4, 2, song.ErrStopSong)
	fill(1, 0, song.ErrStopSong)
	read(1, 1, nil)
	read(4, 2, song.ErrStopSong)
	read(1, 0, song.ErrStopSong)
}

type blockedTick struct {
	started chan struct{}
	resume  chan struct{}
	sequence
}

func (src *blockedTick) Tick(out *sampler.Sampler) error {
	if src.ticks == 0 {
		close(src.started)
		<-src.resume
	}

	return src.sequence.Tick(out)
}

func TestBufferOwnership(t *testing.T) {
	src := &blockedTick{started: make(chan struct{}), resume: make(chan struct{}), sequence: sequence{sizes: []int{12}}}
	player := renderer(t, src)
	buffer, err := pull.NewBuffer(player, 8)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := pull.NewBuffer(player, 8); err != pull.ErrInUse {
		t.Fatal("second owner:", err)
	}

	var frames [8]mixing.StereoFrame
	if _, err := player.Render(frames[:]); err != pull.ErrInUse {
		t.Fatal("direct render on buffered source:", err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := buffer.Fill(8)
		done <- err
	}()
	<-src.started
	_, fillErr := buffer.Fill(1)
	_, readErr := buffer.Read(frames[:])
	commandErr := player.Schedule(pull.Command{Frame: 3, Value: 0})
	close(src.resume)
	if err := <-done; err != nil || fillErr != pull.ErrInUse || readErr != pull.ErrUnderrun || commandErr != nil {
		t.Fatal(err, fillErr, readErr, commandErr)
	}

	if err := player.Schedule(pull.Command{Frame: player.Frame(), Value: 1}); err != nil {
		t.Fatal(err)
	}

	if count, err := buffer.Read(frames[:]); count != 8 || err != nil || frames[2] != numbered(2) || frames[3] != (mixing.StereoFrame{}) || frames[7] != (mixing.StereoFrame{}) {
		t.Fatal(count, err, frames)
	}

	if count, err := buffer.Fill(8); count != 4 || err != song.ErrStopSong {
		t.Fatal(count, err)
	}

	if count, err := buffer.Read(frames[:]); count != 4 || err != song.ErrStopSong || frames[0] != numbered(8) {
		t.Fatal(count, err, frames)
	}

	if err := player.Schedule(pull.Command{}); err != song.ErrStopSong {
		t.Fatal("command after stop:", err)
	}
}

func TestConcurrentBuffer(t *testing.T) {
	src := &sequence{sizes: make([]int, 1000)}
	total := 0
	for idx := range src.sizes {
		src.sizes[idx] = 1 + idx%83
		total += src.sizes[idx]
	}

	buffer := buffered(t, src, 97)
	ctx := t.Context()
	done := make(chan error, 1)
	go func() {
		for ctx.Err() == nil {
			_, err := buffer.Fill(31)
			if err == pull.ErrOverflow {
				runtime.Gosched()
			} else if err != nil {
				done <- err
				return
			}
		}
	}()
	var frames [53]mixing.StereoFrame
	position := 0
	for request := 0; ; request++ {
		count, err := buffer.Read(frames[:1+request%len(frames)])
		for _, frame := range frames[:count] {
			if frame != numbered(position) {
				t.Fatalf("frame %d: %v",
					position,
					frame)
			}

			position++
		}
		if err == song.ErrStopSong {
			break
		}

		if err == pull.ErrUnderrun {
			runtime.Gosched()
		} else if err != nil {
			t.Fatal(err)
		}
	}

	if err := <-done; err != song.ErrStopSong || position != total || buffer.Buffered() != 0 {
		t.Fatal(err, position, total, buffer.Buffered())
	}
}

func TestCommandLatency(t *testing.T) {
	const lead = 2048
	sizes := [...]int{1, 31, 127, 128, 129, 511, 959, 960, 961, 1537, 2048}
	src := &sequence{sizes: make([]int, 128)}
	for idx := range src.sizes {
		src.sizes[idx] = 960
	}

	player := renderer(t, src)
	buffer, err := pull.NewBuffer(player, lead)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := buffer.Fill(lead); err != nil {
		t.Fatal(err)
	}

	var frames [lead]mixing.StereoFrame
	var markers []int
	position, detected := 0, 0
	for request := range 10*len(sizes) + 1 {
		size := sizes[request%len(sizes)]
		if request < 10*len(sizes) {
			target := player.Frame()
			markers = append(markers, position+lead)
			if err := player.Schedule(pull.Command{Frame: target, Value: 0}); err != nil {
				t.Fatal(err)
			}

			if err := player.Schedule(pull.Command{Frame: target + 1, Value: 1}); err != nil {
				t.Fatal(err)
			}
		} else {
			size = lead
		}

		if count, err := buffer.Read(frames[:size]); count != size || err != nil {
			t.Fatal(count, err)
		}

		for _, frame := range frames[:size] {
			if frame == (mixing.StereoFrame{}) {
				if detected >= len(markers) || markers[detected] != position {
					t.Fatalf("unexpected mute at frame %d, marker %d",
						position,
						detected)
				}

				detected++
			}

			position++
		}

		if count, err := buffer.Fill(size); count != size || err != nil {
			t.Fatal(count, err)
		}
	}

	if detected != len(markers) {
		t.Fatalf("got %d of %d markers",
			detected,
			len(markers))
	}

	t.Logf("%d markers, %d frames of lead, zero frame jitter",
		detected,
		lead)
}

type repeatedTick []mixing.StereoFrame

func (tick repeatedTick) Tick(output *sampler.Sampler) error {
	output.Stereo.Frames = tick
	return nil
}

func TestWarmedPullAllocs(t *testing.T) {
	player := renderer(t, make(repeatedTick, 960))
	buffer, err := pull.NewBuffer(player, 257)
	if err != nil {
		t.Fatal(err)
	}

	var frames [129]mixing.StereoFrame
	allocs := testing.AllocsPerRun(1000, func() {
		if err := player.Schedule(pull.Command{Frame: player.Frame() + 3, Value: 0.5, RampFrames: 32}); err != nil {
			t.Fatal(err)
		}

		if count, err := buffer.Fill(len(frames)); count != len(frames) || err != nil {
			t.Fatal(count, err)
		}

		if count, err := buffer.Read(frames[:]); count != len(frames) || err != nil {
			t.Fatal(count, err)
		}
	})
	if allocs != 0 {
		t.Fatalf("%.2f allocations per pull cycle",
			allocs)
	}
}

func BenchmarkBufferedRead(b *testing.B) {
	for _, workload := range []struct {
		name string
		size int
	}{
		{"Short", 128},
		{"Tick", 960},
		{"Long", 2048},
	} {
		b.Run(workload.name, func(b *testing.B) {
			depth := (1 << 20) / workload.size * workload.size
			buffer := buffered(b, make(repeatedTick, 960), depth)
			dst := make([]mixing.StereoFrame, workload.size)
			if _, err := buffer.Fill(depth); err != nil {
				b.Fatal(err)
			}

			b.ReportAllocs()
			remaining := depth
			for b.Loop() {
				if remaining == 0 {
					b.StopTimer()
					if _, err := buffer.Fill(depth); err != nil {
						b.Fatal(err)
					}

					remaining = depth
					b.StartTimer()
				}

				count, err := buffer.Read(dst)
				if count != len(dst) || err != nil {
					b.Fatal(count, err)
				}

				remaining -= count
			}
		})
	}
}

func TestBufferError(t *testing.T) {
	failure := errors.New("source failure")
	buffer := buffered(t, &sequence{sizes: []int{5}, end: failure}, 4)
	var dst [4]mixing.StereoFrame
	if count, err := buffer.Fill(3); count != 3 || err != nil {
		t.Fatal(count, err)
	}

	if count, err := buffer.Read(dst[:3]); count != 3 || err != nil {
		t.Fatal(count, err)
	}

	if count, err := buffer.Fill(4); count != 2 || err != failure {
		t.Fatal(count, err)
	}

	if count, err := buffer.Read(dst[:]); count != 2 || err != failure || dst[0] != numbered(3) || dst[1] != numbered(4) || dst[2] != (mixing.StereoFrame{}) {
		t.Fatal(count, err, dst)
	}
}
