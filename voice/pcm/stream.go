package pcm

import (
	"context"
	"errors"
	"io"
	"math"
	"sync/atomic"

	"github.com/gotracker/playback/mixing/volume"
)

var ErrUnderrun = errors.New("sample page not ready")

type PageDecoder func(ctx context.Context, first int, dst []volume.Matrix) error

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
		stream.pages[idx].first.Store(-1)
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

			if s.pageAt(req.first) == nil {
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

				if req.first > 0 && s.pages[next].first.Load() == int64(req.first-s.pageFrames) {
					next = (next + 1) % len(s.pages)
				}

				spare = s.pages[next].replace(req.first, spare)
				next = (next + 1) % len(s.pages)
			}

			s.pending.CompareAndSwap(int64(req.first)+1, 0)
			if req.ready != nil {
				close(req.ready)
			}
		}
	}
}

func (s *Stream) pageAt(first int) *streamPage {
	for idx := range s.pages {
		page := &s.pages[idx]
		if page.first.Load() == int64(first) {
			return page
		}
	}

	return nil
}

func (s *Stream) request(first int) {
	key := int64(first) + 1
	if s.pending.Load() == key || s.pending.Swap(key) == key {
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

	offset := index % s.pageFrames
	first := index - offset
	frame, ok := s.pageAt(first).read(first, offset)
	if !ok {
		s.request(first)
		s.underruns.Add(1)
		return volume.Matrix{Channels: s.channels}, ErrUnderrun
	}

	if offset >= s.pageFrames/2 && s.length-first > s.pageFrames {
		next := first + s.pageFrames
		if s.pageAt(next) == nil {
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
