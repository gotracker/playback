package pull

import (
	"sync/atomic"

	"github.com/gotracker/playback/mixing"
)

const BlockFrames = 128

type automation struct {
	incoming    chan Command
	outstanding atomic.Int32
	frame       atomic.Uint64
	scheduled   [CommandCapacity]Command
	count       int
	gain        control
	balance     control
}

func (r *Renderer) Frame() uint64 {
	return r.host.frame.Load()
}

func (r *Renderer) Schedule(command Command) error {
	if r.stopped.Load() {
		return r.end
	}

	if !command.valid() {
		return ErrInvalidCommand
	}

	if r.host.outstanding.Add(1) > CommandCapacity {
		r.host.outstanding.Add(-1)
		return ErrQueueFull
	}

	r.host.incoming <- command
	return nil
}

func (host *automation) render(dst, src []mixing.StereoFrame) {
	position := host.frame.Load()
	for range len(host.incoming) {
		command := <-host.incoming
		index := host.count
		for index > 0 && host.scheduled[index-1].Frame <= command.Frame {
			host.scheduled[index] = host.scheduled[index-1]
			index--
		}

		host.scheduled[index] = command
		host.count++
	}

	for len(dst) > 0 {
		size := len(dst)
		if host.count > 0 {
			next := host.scheduled[host.count-1]
			if next.Frame <= position {
				if next.Parameter == Gain {
					host.gain.set(next)
				} else {
					host.balance.set(next)
				}

				host.count--
				host.outstanding.Add(-1)
				continue
			}

			size = int(min(uint64(size), next.Frame-position))
		}

		host.apply(dst[:size], src[:size])
		dst, src = dst[size:], src[size:]
		position += uint64(size)
	}

	host.frame.Store(position)
}

func (host *automation) apply(dst, src []mixing.StereoFrame) {
	if host.gain.remaining == 0 && host.balance.remaining == 0 && host.gain.value == 1 && host.balance.value == 0 {
		copy(dst, src)
		return
	}

	for idx, sample := range src {
		gain, balance := host.gain.advance(), host.balance.advance()
		dst[idx][0] = sample[0] * (gain * (1 - max(0, balance)))
		dst[idx][1] = sample[1] * (gain * (1 + min(0, balance)))
	}
}
