package mixing

import (
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
)

type paulaOutput struct {
	settings sampling.PaulaSettings
	dac      [2]sampling.Paula
	held     StereoFrame
}

func NewST3PaulaMixer(master uint8, model sampling.PaulaModel) *ST3Mixer {
	mix := newST3Mixer(master)
	mix.dacClock = sampling.PaulaClockHz
	mix.divisor = (sampling.PaulaClockHz + mix.clock/2) / mix.clock
	mix.paula = &paulaOutput{settings: sampling.PaulaSettings{Model: model}}
	return mix
}

func (out *paulaOutput) render(mix *ST3Mixer, pos sampling.Pos, frames []StereoFrame) {
	next := 0
	for idx := range frames {
		pos.SetPhase(uint32((mix.phase << 32) / mix.scale))
		for side := range out.dac {
			frames[idx][side] = out.dac[side].Sample(out.settings, pos, 0, func(offset int) volume.Matrix {
				level := out.held[side]
				if offset > 0 {
					level = mix.post[(1024+mix.sums[next+offset-1][side])&2047]
				}

				return volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{level}}
			})
		}

		mix.phase += mix.dacClock
		for mix.phase >= mix.scale {
			mix.phase -= mix.scale
			pair := mix.sums[next]
			out.held = StereoFrame{mix.post[(1024+pair[0])&2047], mix.post[(1024+pair[1])&2047]}
			next++
		}
	}
}
