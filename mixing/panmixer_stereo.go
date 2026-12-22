package mixing

import (
	"math"

	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/volume"
)

// PanMixerStereo is a mixer that's specialized for mixing stereo audio content
var PanMixerStereo PanMixer = &panMixerStereo{}

type panMixerStereo struct {
	profile panning.MixProfile
}

// Dolby Pro Logic II surround encoding: feed surrounds as equal-magnitude,
// opposite-phase signals to L/R (nominal +90/-90deg). We approximate using
// out-of-phase amplitudes.
const surroundScale = volume.Volume(1 / math.Sqrt2)

var ft2Pan = func() [257]volume.Volume {
	var levels [257]volume.Volume
	for index := range levels {
		levels[index] = volume.Volume(math.Round(65536*math.Sqrt(float64(index)/256)) / 65536)
	}

	return levels
}()

func stereoLevels(pan panning.Position, profile panning.MixProfile) StereoFrame {
	if pan == panning.SurroundPosition {
		return StereoFrame{surroundScale, -surroundScale}
	}

	var d volume.Volume
	if pan.Distance > 0 {
		d = 1 / volume.Volume(pan.Distance*pan.Distance)
	}

	switch profile {
	case panning.Compatible, panning.SoftBalance:
		right := max(0, min(256, math.Round(float64(panning.FromStereoPosition(pan, 0, 256)))))
		left := 256 - right
		if profile == panning.SoftBalance {
			left, right = min(left, 128), min(right, 128)
		}

		return StereoFrame{d * volume.Volume(left/256), d * volume.Volume(right/256)}
	case panning.CompatibleFT2:
		right := max(0, min(255, int(math.Round(float64(panning.FromStereoPosition(pan, 0, 256))))))
		return StereoFrame{d * ft2Pan[256-right], d * ft2Pan[right]}
	}

	s, c := math.Sincos(float64(pan.Angle))
	return StereoFrame{d * volume.Volume(s), d * volume.Volume(c)}
}

func (p panMixerStereo) GetMixingMatrix(pan panning.Position, stereoSeparation float32) panning.PanMixer {
	matrix, width := p.stereoPan(pan, stereoSeparation)
	return panning.MixerStereo{Matrix: matrix, StereoSeparationFunc: width.applyMatrix}
}

func (p panMixerStereo) stereoPan(pan panning.Position, stereoSeparation float32) (volume.Matrix, stereoWidth) {
	g := stereoLevels(pan, p.profile)

	return volume.Matrix{StaticMatrix: volume.StaticMatrix{g[0], g[1]}, Channels: 2}, newStereoWidth(stereoSeparation)
}

func (p panMixerStereo) NumChannels() int {
	return 2
}
