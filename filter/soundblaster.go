package filter

import (
	"math"

	"github.com/gotracker/playback/mixing/volume"
)

type SoundBlasterLPF struct {
	rate           int
	gain, fb1, fb2 float64
	delay          [len(volume.StaticMatrix{})][2]float64
}

func (filter *SoundBlasterLPF) SetPlaybackRate(rate int) {
	if filter.rate == rate {
		return
	}

	const cutoff = 3200
	*filter = SoundBlasterLPF{rate: rate}
	if rate <= 2*cutoff {
		return
	}

	warp := math.Tan(math.Pi * cutoff / float64(rate))
	square := warp * warp
	norm := 1 / (1 + math.Sqrt2*warp + square)
	filter.gain = square * norm
	filter.fb1 = 2 * (1 - square) * norm
	filter.fb2 = (math.Sqrt2*warp - 1 - square) * norm
}

func (filter *SoundBlasterLPF) ProcessChannel(channel int, input volume.Volume) volume.Volume {
	if filter.gain == 0 {
		return input
	}

	delay := &filter.delay[channel]
	scaled := float64(input) * filter.gain
	output := scaled + delay[0]
	delay[0] = 2*scaled + filter.fb1*output + delay[1]
	delay[1] = scaled + filter.fb2*output
	return volume.Volume(output)
}
