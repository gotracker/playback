package pull

import (
	"errors"
	"math"
	"sync/atomic"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
)

const (
	BlockFrames     = 128
	CommandCapacity = 64
)

var (
	ErrQueueFull      = errors.New("pull: command queue full")
	ErrInvalidCommand = errors.New("pull: invalid host parameter or value")
)

type Parameter uint8

const (
	Gain Parameter = iota
	Balance
)

type Command struct {
	Frame      uint64
	Parameter  Parameter
	Value      float32
	RampFrames uint32
}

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

	switch command.Parameter {
	case Gain:
		if !(command.Value >= 0 && command.Value <= math.MaxFloat32) {
			return ErrInvalidCommand
		}
	case Balance:
		if !(command.Value >= -1 && command.Value <= 1) {
			return ErrInvalidCommand
		}
	default:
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

type control struct {
	value     float64
	step      float64
	target    float64
	remaining uint32
}

func (param *control) set(command Command) {
	param.target = float64(command.Value)
	param.remaining = command.RampFrames
	if param.remaining == 0 {
		param.value = param.target
	} else {
		param.step = (param.target - param.value) / float64(param.remaining)
	}
}

func (param *control) advance() volume.Volume {
	if param.remaining != 0 {
		param.remaining--
		if param.remaining == 0 {
			param.value = param.target
		} else {
			param.value += param.step
		}
	}

	return volume.Volume(param.value)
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
