package mixing

import (
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/volume"
)

type PanBuffer struct {
	matrix volume.Matrix
	width  stereoWidth
}

func (buf *PanBuffer) Set(mixer PanMixer, pan panning.Position, separation float32) panning.PanMixer {
	switch typed := mixer.(type) {
	case *panMixerMono:
		buf.matrix = volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{typed.gain}}
	case *panMixerStereo:
		buf.matrix, buf.width = typed.stereoPan(pan, separation)
		return buf
	case *panMixerQuad:
		buf.matrix = quadPan(pan)
	default:
		return mixer.GetMixingMatrix(pan, separation)
	}

	return &buf.matrix
}

func (buf *PanBuffer) ApplyToMatrix(input volume.Matrix) volume.Matrix {
	return buf.width.applyMatrix(buf.matrix.ApplyToMatrix(input))
}

func (buf *PanBuffer) Apply(gain volume.Volume) volume.Matrix {
	return buf.width.applyMatrix(buf.matrix.Apply(gain))
}
