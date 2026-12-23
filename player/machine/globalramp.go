package machine

import (
	"slices"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
)

type globalRamp struct {
	started              bool
	current, destination int
	remaining, amount    int
	levels               []volume.Volume
}

func (r *globalRamp) prepare(rate, frames int, global, master volume.Volume, legacy bool) []volume.Volume {
	const unity = 256 << 12
	target := int(global * unity)
	if !r.started {
		r.started, r.current, r.destination = true, target, target
	}

	if target != r.destination {
		r.amount = mixing.RampSamples(rate, target > r.destination)
		r.destination, r.remaining = target, r.amount
	}

	if r.remaining == 0 {
		return nil
	}

	delta := target - r.current
	if legacy {
		limit := max(50, 10000/(r.amount+1))
		minimum := max(delta, -delta)/(limit+1) + 1
		if minimum > r.remaining {
			r.remaining += ((minimum - r.remaining + r.amount - 1) / r.amount) * r.amount
		}
	}

	step := delta / r.remaining
	count := min(frames, r.remaining)
	r.levels = slices.Grow(r.levels[:0], count)[:count]
	for index := range r.levels {
		r.current += step
		r.levels[index] = volume.Volume(r.current) / unity * master
	}

	r.remaining -= count
	if r.remaining == 0 {
		r.current = target
	}

	return r.levels
}

func (r *globalRamp) premix(frames int, gain volume.Volume, reuse bool) ([]volume.Volume, volume.Volume) {
	length := len(r.levels)
	if gain == 0 {
		length = frames
		gain = 1
	}

	if !reuse {
		levels := make([]volume.Volume, length)
		copy(levels, r.levels)
		return levels, gain
	}

	count := len(r.levels)
	r.levels = slices.Grow(r.levels, length-count)[:length]
	clear(r.levels[count:])
	return r.levels, gain
}
