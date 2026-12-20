package pcm

import (
	"context"
	"errors"
	"io"
	"math"
	"sync"
	"sync/atomic"

	"github.com/gotracker/playback/mixing/volume"
)

var ErrUnderrun = errors.New("sample page not ready")

type StreamConfig struct {
	PageFrames int
	Pages      int
}

type PageDecoder func(ctx context.Context, first int, dst []volume.Matrix) error

type streamPage struct {
	mu     sync.RWMutex
	first  int
	frames []volume.Matrix
}

type pageRequest struct {
	first int
	ready chan struct{}
}

type Stream struct {
	baseSampleData
	pageFrames int
	pages      []streamPage
	requests   chan pageRequest
	pending    atomic.Int64
	underruns  atomic.Uint64
	ctx        context.Context
	cancel     context.CancelCauseFunc
	done       chan struct{}
}

func (cfg StreamConfig) normalize(length, channels int) (StreamConfig, error) {
	if cfg.PageFrames == 0 {
		cfg.PageFrames = 4096
	}

	if cfg.Pages == 0 {
		cfg.Pages = 4
	}

	if length <= 0 || channels < 1 || channels > len(volume.StaticMatrix{}) || cfg.PageFrames < 1 || cfg.Pages < 2 {
		return StreamConfig{}, errors.New("invalid sample or stream dimensions")
	}

	cfg.PageFrames = min(cfg.PageFrames, length)
	cfg.Pages = min(cfg.Pages, max(2, 1+(length-1)/cfg.PageFrames))
	if cfg.Pages > math.MaxInt/64 || cfg.PageFrames > math.MaxInt/32/(cfg.Pages+1) {
		return StreamConfig{}, ErrIndexOutOfRange
	}

	return cfg, nil
}

func NewStream(length, channels int, cfg StreamConfig, decode PageDecoder) (*Stream, error) {
	cfg, err := cfg.normalize(length, channels)
	if err != nil {
		return nil, err
	}

	if decode == nil {
		return nil, errors.New("missing sample decoder")
	}

	ctx, cancel := context.WithCancelCause(context.Background())
	stream := &Stream{
		baseSampleData: baseSampleData{length: length, channels: channels},
		pageFrames:     cfg.PageFrames,
		pages:          make([]streamPage, cfg.Pages),
		requests:       make(chan pageRequest, cfg.Pages),
		ctx:            ctx,
		cancel:         cancel,
		done:           make(chan struct{}),
	}

	for idx := range stream.pages {
		stream.pages[idx].first = -1
		stream.pages[idx].frames = make([]volume.Matrix, cfg.PageFrames)
	}

	go stream.run(decode)
	stream.request(0)
	return stream, nil
}

func NewPCMStream(src io.ReaderAt, length, channels int, format SampleDataFormat, cfg StreamConfig) (*Stream, error) {
	cfg, err := cfg.normalize(length, channels)
	if err != nil {
		return nil, err
	}

	if src == nil || format > SampleDataFormat64BitBEFloat {
		return nil, errors.New("invalid PCM stream source or format")
	}

	stride := channels * getSampleBytes(format)
	if int64(length) > math.MaxInt64/int64(stride) {
		return nil, ErrIndexOutOfRange
	}

	buf := make([]byte, cfg.PageFrames*stride)
	reader := NewFrameReader(NewSample(buf, cfg.PageFrames, channels, format))
	return NewStream(length, channels, cfg, func(ctx context.Context, first int, dst []volume.Matrix) error {
		page := buf[:len(dst)*stride]
		count, err := src.ReadAt(page, int64(first)*int64(stride))
		if count != len(page) {
			if err != nil {
				return err
			}

			return io.ErrUnexpectedEOF
		}

		for idx := range dst {
			dst[idx], err = reader.ReadFrame(idx)
			if err != nil {
				return err
			}
		}

		return nil
	})
}

func (s *Stream) run(decode PageDecoder) {
	defer close(s.done)
	spare := make([]volume.Matrix, s.pageFrames)
	next := 0
	for {
		select {
		case <-s.ctx.Done():
			return
		case req := <-s.requests:
			if s.ctx.Err() != nil {
				return
			}

			if _, ok := s.lookup(req.first); !ok {
				count := min(s.pageFrames, s.length-req.first)
				if err := decode(s.ctx, req.first, spare[:count:count]); err != nil {
					s.cancel(err)
					return
				}

				for _, frame := range spare[:count] {
					if frame.Channels != s.channels {
						s.cancel(errors.New("decoded sample channel count mismatch"))
						return
					}
				}

				if req.first > 0 && s.pages[next].first == req.first-s.pageFrames {
					next = (next + 1) % len(s.pages)
				}

				page := &s.pages[next]
				page.mu.Lock()
				page.first = req.first
				page.frames, spare = spare, page.frames
				page.mu.Unlock()
				next = (next + 1) % len(s.pages)
			}

			s.pending.CompareAndSwap(int64(req.first)+1, 0)
			if req.ready != nil {
				close(req.ready)
			}
		}
	}
}

func (s *Stream) lookup(index int) (volume.Matrix, bool) {
	first := index - index%s.pageFrames
	for idx := range s.pages {
		page := &s.pages[idx]
		if !page.mu.TryRLock() {
			continue
		}

		if page.first == first {
			frame := page.frames[index-first]
			page.mu.RUnlock()
			return frame, true
		}

		page.mu.RUnlock()
	}

	return volume.Matrix{}, false
}

func (s *Stream) request(first int) {
	key := int64(first) + 1
	if s.pending.Swap(key) == key {
		return
	}

	select {
	case s.requests <- pageRequest{first: first}:
	default:
		s.pending.CompareAndSwap(key, 0)
	}
}

func (s *Stream) Prime(ctx context.Context, index int) error {
	if index < 0 || index >= s.length {
		return ErrIndexOutOfRange
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	ready := make(chan struct{})
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.ctx.Done():
		return context.Cause(s.ctx)
	case s.requests <- pageRequest{first: index - index%s.pageFrames, ready: ready}:
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.ctx.Done():
		return context.Cause(s.ctx)
	case <-ready:
		return nil
	}
}

func (s *Stream) ReadFrame(index int) (volume.Matrix, error) {
	if index < 0 || index >= s.length {
		return volume.Matrix{}, ErrIndexOutOfRange
	}

	if s.ctx.Err() != nil {
		return volume.Matrix{Channels: s.channels}, context.Cause(s.ctx)
	}

	frame, ok := s.lookup(index)
	if !ok {
		s.request(index - index%s.pageFrames)
		s.underruns.Add(1)
		return volume.Matrix{Channels: s.channels}, ErrUnderrun
	}

	offset := index % s.pageFrames
	if offset >= s.pageFrames/2 && s.length-(index-offset) > s.pageFrames {
		next := index - offset + s.pageFrames
		if _, ready := s.lookup(next); !ready {
			s.request(next)
		}
	}

	return frame, nil
}

func (s *Stream) Underruns() uint64        { return s.underruns.Load() }
func (s *Stream) Channels() int            { return s.channels }
func (s *Stream) Length() int              { return s.length }
func (s *Stream) Format() SampleDataFormat { return SampleDataFormatNative }
func (s *Stream) Base64() string           { return "" }
func (s *Stream) Tell() int                { return s.pos }
func (s *Stream) Seek(index int)           { s.pos = index }

func (s *Stream) Read() (volume.Matrix, error) {
	frame, err := s.ReadFrame(s.pos)
	if err == nil {
		s.pos++
	}

	return frame, err
}

func (s *Stream) Close() error {
	s.cancel(io.ErrClosedPipe)
	<-s.done
	return nil
}
