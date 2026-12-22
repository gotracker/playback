package pcm

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strconv"
	"sync"
	"testing"

	"github.com/gotracker/playback/mixing/volume"
)

func BenchmarkStreamEightTaps(b *testing.B) {
	const pageFrames = 1024
	data := make([]byte, 4*pageFrames)
	stream, err := NewPCMStream(bytes.NewReader(data), len(data), 1, SampleDataFormat8BitSigned, StreamConfig{PageFrames: pageFrames})
	if err != nil {
		b.Fatal(err)
	}

	defer stream.Close()
	for page := range 4 {
		if err := stream.Prime(b.Context(), page*pageFrames); err != nil {
			b.Fatal(err)
		}
	}

	for _, name := range []string{"FirstHalf", "ReadAhead"} {
		b.Run(name, func(b *testing.B) {
			base := 2 * pageFrames
			if name == "ReadAhead" {
				base += pageFrames / 2
			}

			b.ReportAllocs()
			offset := 0
			for b.Loop() {
				for tap := range 8 {
					if _, err := stream.ReadFrame(base + offset + tap); err != nil {
						b.Fatal(err)
					}
				}

				offset = (offset + 1) % (pageFrames/2 - 7)
			}
		})
	}
}

func TestStreamBoundedReads(t *testing.T) {
	data := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14}
	stream, err := NewPCMStream(bytes.NewReader(data), 7, 2, SampleDataFormat8BitSigned, StreamConfig{PageFrames: 2, Pages: 2})
	if err != nil {
		t.Fatal(err)
	}

	defer stream.Close()
	ref := NewFrameReader(NewSample(data, 7, 2, SampleDataFormat8BitSigned))
	for _, index := range []int{0, 1, 2, 6, 4, 0, 5, 3} {
		if err := stream.Prime(t.Context(), index); err != nil {
			t.Fatal(err)
		}

		stream.Seek(index)
		got, err := stream.Read()
		want, _ := ref.ReadFrame(index)
		if err != nil || got != want || stream.Tell() != index+1 {
			t.Fatalf("frame %d: %v, %v; want %v",
				index,
				got,
				err,
				want)
		}
	}

	if len(stream.pages) != 2 || cap(stream.requests) != 2 || stream.Underruns() != 0 {
		t.Fatal("unexpected cache growth or underrun")
	}

	if _, err := stream.ReadFrame(7); err != ErrIndexOutOfRange {
		t.Fatal(err)
	}
}

func TestStreamReadAheadAfterSeek(t *testing.T) {
	data := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	stream, err := NewPCMStream(bytes.NewReader(data), 12, 1, SampleDataFormat8BitSigned, StreamConfig{PageFrames: 4, Pages: 2})
	if err != nil {
		t.Fatal(err)
	}

	defer stream.Close()
	if err := stream.Prime(t.Context(), 8); err != nil {
		t.Fatal(err)
	}

	if _, err := stream.ReadFrame(3); err != nil {
		t.Fatal(err)
	}

	if err := stream.Prime(t.Context(), 4); err != nil {
		t.Fatal(err)
	}

	if _, err := stream.ReadFrame(3); err != nil {
		t.Fatalf("next page displaced current interpolation tap: %v",
			err)
	}
}

func TestStreamReadAheadAfterEviction(t *testing.T) {
	data := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	stream, err := NewPCMStream(bytes.NewReader(data), len(data), 1, SampleDataFormat8BitSigned, StreamConfig{PageFrames: 4, Pages: 2})
	if err != nil {
		t.Fatal(err)
	}

	defer stream.Close()
	prime := func(index int) {
		t.Helper()
		if err := stream.Prime(t.Context(), index); err != nil {
			t.Fatal(err)
		}
	}

	prime(4)
	if _, err := stream.ReadFrame(3); err != nil {
		t.Fatal(err)
	}

	old := stream.pageAt(4)
	prime(8)
	prime(0)
	if _, ok := old.read(4, 0); old == nil || ok || stream.pageAt(4) != nil {
		t.Fatal("evicted page still readable")
	}

	if _, err := stream.ReadFrame(3); err != nil {
		t.Fatal(err)
	}

	prime(0)
	if frame, err := stream.ReadFrame(4); err != nil || frame.Get(0) != 5.0/128 || stream.Underruns() != 0 {
		t.Fatalf("read-ahead after eviction: %v, %v",
			frame,
			err)
	}
}

func BenchmarkStreamRequests(b *testing.B) {
	for _, pages := range []int{4, 256} {
		b.Run(strconv.Itoa(pages), func(b *testing.B) {
			stream := Stream{requests: make(chan pageRequest, pages), pending: newPendingPages(pages)}
			for first := range pages {
				stream.request(first)
			}

			next := pages
			b.ReportAllocs()
			for b.Loop() {
				stream.finishRequest(<-stream.requests)
				stream.request(next)
				next++
			}
		})
	}
}

func TestStreamRequestWrap(t *testing.T) {
	stream := Stream{requests: make(chan pageRequest, 3), pending: newPendingPages(3)}
	stream.request(0)
	stream.request(1)
	for first := range 12 {
		active := <-stream.requests
		if active.first != first {
			t.Fatalf("request %d, want %d",
				active.first,
				first)
		}

		stream.request(first + 2)
		for offset := range 3 {
			stream.request(first + offset)
		}

		if len(stream.requests) != 2 {
			t.Fatalf("duplicate at %d: %d queued",
				first,
				len(stream.requests))
		}

		stream.finishRequest(active)
	}
}

func TestStreamAlternatingRequests(t *testing.T) {
	started := make(chan struct{})
	resume := make(chan struct{})
	stream, err := NewStream(24, 1, StreamConfig{PageFrames: 4, Pages: 3}, func(ctx context.Context, first int, dst []volume.Matrix) error {
		if first == 0 {
			close(started)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-resume:
			}
		}

		for index := range dst {
			dst[index] = volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{volume.Volume(first + index)}}
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	defer stream.Close()
	<-started
	miss := func(index int) {
		if _, err := stream.ReadFrame(index); err != ErrUnderrun {
			t.Fatalf("expected a miss at %d, got %v",
				index,
				err)
		}
	}

	if allocs := testing.AllocsPerRun(100, func() {
		miss(4)
		miss(0)
		miss(8)
	}); allocs != 0 || len(stream.requests) != 2 {
		t.Fatalf("alternating misses: %d queued requests, %g allocations",
			len(stream.requests),
			allocs)
	}

	miss(12)
	miss(16)
	if len(stream.requests) != 3 {
		t.Fatal("expected three distinct queued pages")
	}

	close(resume)
	if err := stream.Prime(t.Context(), 12); err != nil {
		t.Fatal(err)
	}

	miss(16)
	if err := stream.Prime(t.Context(), 12); err != nil {
		t.Fatal(err)
	}

	if frame, err := stream.ReadFrame(16); err != nil || frame.Get(0) != 16 {
		t.Fatalf("retry after full queue: %v, %v",
			frame,
			err)
	}
}

func TestStreamUnderrunAndRecovery(t *testing.T) {
	blocked := make(chan struct{})
	started := make(chan struct{})
	stream, err := NewStream(1000, 2, StreamConfig{PageFrames: 8, Pages: 2}, func(ctx context.Context, first int, dst []volume.Matrix) error {
		if first == 0 {
			close(started)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-blocked:
			}
		}

		for idx := range dst {
			dst[idx] = volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{.75, -.5}}
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	defer stream.Close()
	<-started
	for index := range 1000 {
		frame, err := stream.ReadFrame(index)
		if err != ErrUnderrun || frame != (volume.Matrix{Channels: 2}) {
			t.Fatalf("underrun: %v, %v",
				frame,
				err)
		}
	}

	if stream.Underruns() != 1000 || len(stream.requests) > 2 {
		t.Fatal("misses escaped the request bound")
	}

	close(blocked)
	if err := stream.Prime(t.Context(), 999); err != nil {
		t.Fatal(err)
	}

	if allocs := testing.AllocsPerRun(100, func() {
		frame, err := stream.ReadFrame(999)
		if err != nil || frame.Get(1) != -.5 {
			t.Fatal("no recovery")
		}
	}); allocs != 0 {
		t.Fatalf("cached read allocated %g objects",
			allocs)
	}
}

func TestStreamConcurrentEviction(t *testing.T) {
	data := make([]byte, 4096)
	for idx := range data {
		data[idx] = byte(idx*23 + idx/64)
	}

	stream, err := NewPCMStream(bytes.NewReader(data), len(data)/2, 2, SampleDataFormat8BitSigned, StreamConfig{PageFrames: 32, Pages: 2})
	if err != nil {
		t.Fatal(err)
	}

	defer stream.Close()
	ref := NewFrameReader(NewSample(data, len(data)/2, 2, SampleDataFormat8BitSigned))
	var workers sync.WaitGroup
	for worker := range 4 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for idx := range 2048 {
				index := (idx + worker*389) % stream.Length()
				if idx%64 == 0 {
					if err := stream.Prime(t.Context(), index); err != nil {
						t.Error(err)
						return
					}
				}

				got, err := stream.ReadFrame(index)
				if err == ErrUnderrun && got == (volume.Matrix{Channels: 2}) {
					continue
				}

				want, _ := ref.ReadFrame(index)
				if err != nil || got != want {
					t.Errorf("frame %d under eviction: %v, %v; want %v",
						index,
						got,
						err,
						want)
					return
				}
			}
		}()
	}

	workers.Wait()
}

func TestStreamFailureAndClose(t *testing.T) {
	broken, err := NewPCMStream(bytes.NewReader([]byte{0}), 4, 1, SampleDataFormat16BitLESigned, StreamConfig{})
	if err != nil {
		t.Fatal(err)
	}

	defer broken.Close()
	if err := broken.Prime(t.Context(), 0); !errors.Is(err, io.EOF) {
		t.Fatalf("truncated page: %v",
			err)
	}

	stream, err := NewStream(1, 1, StreamConfig{}, func(ctx context.Context, first int, dst []volume.Matrix) error {
		<-ctx.Done()
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := stream.ReadFrame(0); err != io.ErrClosedPipe {
		t.Fatalf("read after close: %v",
			err)
	}
}
