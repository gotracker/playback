package mixing

import (
	"math"

	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/volume"
)

// PanMixerStereo is a mixer that's specialized for mixing stereo audio content
var PanMixerStereo PanMixer = &panMixerStereo{}

type panMixerStereo struct{}

// Dolby Pro Logic II surround encoding: feed surrounds as equal-magnitude,
// opposite-phase signals to L/R (nominal +90/-90deg). We approximate using
// out-of-phase amplitudes and bypass additional stereo separation to
// preserve phase cues for downstream decoders.
const surroundScale = volume.Volume(1 / math.Sqrt2)

func stereoLevels(pan panning.Position) StereoFrame {
	if pan == panning.SurroundPosition {
		return StereoFrame{surroundScale, -surroundScale}
	}

	s, c := math.Sincos(float64(pan.Angle))
	var d volume.Volume
	if pan.Distance > 0 {
		d = 1 / volume.Volume(pan.Distance*pan.Distance)
	}

	return StereoFrame{d * volume.Volume(s), d * volume.Volume(c)}
}

type stereoWidth struct {
	separation float32
	mid, side  volume.Volume
}

func newStereoWidth(separation float32) stereoWidth {
	return stereoWidth{separation, volume.Volume(1.0 / (1.0 + separation)), volume.Volume(separation * 0.5)}
}

func (w stereoWidth) apply(l, r volume.Volume) (volume.Volume, volume.Volume) {
	if w.separation >= 1 {
		return l, r
	}

	if w.separation <= 0 {
		mono := (l + r) / volume.StereoCoeff
		v := mono * volume.StereoCoeff
		return v, v
	}

	mid := (l + r) * w.mid
	side := (r - l) * w.side
	return mid - side, mid + side
}

func (p panMixerStereo) GetMixingMatrix(pan panning.Position, stereoSeparation float32) panning.PanMixer {
	matrix, width := stereoPan(pan, stereoSeparation)
	return panning.MixerStereo{Matrix: matrix, StereoSeparationFunc: width.applyMatrix}
}

func stereoPan(pan panning.Position, stereoSeparation float32) (volume.Matrix, stereoWidth) {
	g := stereoLevels(pan)
	if pan == panning.SurroundPosition {
		stereoSeparation = 1
	}

	return volume.Matrix{StaticMatrix: volume.StaticMatrix{g[0], g[1]}, Channels: 2}, newStereoWidth(stereoSeparation)
}

func (w stereoWidth) applyMatrix(in volume.Matrix) volume.Matrix {
	if w.separation <= 0 {
		return in.AsMono().AsStereo()
	}

	dry := in.AsStereo()
	dry.StaticMatrix[0], dry.StaticMatrix[1] = w.apply(dry.StaticMatrix[0], dry.StaticMatrix[1])
	return dry
}

func (p panMixerStereo) NumChannels() int {
	return 2
}
