package machine

import (
	"slices"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/output"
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

func applyPremixRamp(block *output.PremixData, prefix []volume.Volume) {
	gain := block.MixerVolume
	if gain == 0 {
		block.MixerVolume = 1
	}

	for _, group := range block.Data {
		for _, stem := range group {
			count := min(len(stem.Data), max(0, len(prefix)-stem.Pos))
			for index := range count {
				stem.Data[index] = stem.Data[index].Apply(prefix[stem.Pos+index] / block.MixerVolume)
			}

			if gain == 0 {
				for index := count; index < len(stem.Data); index++ {
					stem.Data[index].StaticMatrix = volume.StaticMatrix{}
				}
			}
		}
	}
}
