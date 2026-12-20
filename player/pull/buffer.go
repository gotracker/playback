package pull

import (
	"errors"
	"sync/atomic"

	"github.com/gotracker/playback/mixing"
)

var (
	ErrUnderrun = errors.New("pull: insufficient buffered audio")
	ErrOverflow = errors.New("pull: insufficient free audio buffer space")
)

const (
	endFlag   int64 = 1
	frameUnit int64 = 2
)

type Buffer struct {
	renderer  *Renderer
	frames    []mixing.StereoFrame
	write     int
	read      int
	published atomic.Int64
	filling   atomic.Bool
}

func NewBuffer(renderer *Renderer, capacity int) (*Buffer, error) {
	if renderer == nil || capacity <= 0 {
		return nil, errors.New("pull: buffer requires a renderer and positive frame capacity")
	}

	if !renderer.owned.CompareAndSwap(false, true) {
		return nil, ErrInUse
	}

	buffer := &Buffer{renderer: renderer, frames: make([]mixing.StereoFrame, capacity)}
	if renderer.end != nil {
		buffer.published.Store(endFlag)
	}

	return buffer, nil
}

func (b *Buffer) Buffered() int {
	return int(b.published.Load() / frameUnit)
}

func (b *Buffer) Fill(frames int) (int, error) {
	if frames == 0 {
		return 0, nil
	}

	if !b.filling.CompareAndSwap(false, true) {
		return 0, ErrInUse
	}

	defer b.filling.Store(false)
	if b.renderer.end != nil {
		return 0, b.renderer.end
	}

	if frames < 0 || frames > len(b.frames)-b.Buffered() {
		return 0, ErrOverflow
	}

	written := 0
	for written < frames {
		size := min(frames-written, len(b.frames)-b.write)
		count, err := b.renderer.render(b.frames[b.write : b.write+size])
		b.write = (b.write + count) % len(b.frames)
		written += count
		if err != nil {
			break
		}
	}

	publication := int64(written) * frameUnit
	if b.renderer.end != nil {
		b.renderer.stopped.Store(true)
		publication |= endFlag
	}

	b.published.Add(publication)

	return written, b.renderer.end
}

func (b *Buffer) Read(dst []mixing.StereoFrame) (int, error) {
	count := min(len(dst), b.Buffered())
	first := copy(dst[:count], b.frames[b.read:])
	copy(dst[first:count], b.frames)
	b.read = (b.read + count) % len(b.frames)
	remaining := b.published.Add(-int64(count) * frameUnit)
	if count == len(dst) {
		return count, nil
	}

	clear(dst[count:])
	if remaining == endFlag {
		return count, b.renderer.end
	}

	return count, ErrUnderrun
}
