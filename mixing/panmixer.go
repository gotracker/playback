package mixing

import (
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/volume"
)

// PanMixer is a mixer that's specialized for mixing multichannel audio content
type PanMixer interface {
	GetMixingMatrix(pan panning.Position, stereoSeparation float32) panning.PanMixer
	NumChannels() int
}

type PanBuffer struct {
	matrix volume.Matrix
	width  stereoWidth
}

var profileMixers = [...]struct {
	mono   panMixerMono
	stereo panMixerStereo
}{
	panning.Compatible:    {panMixerMono{0.5}, panMixerStereo{panning.Compatible}},
	panning.CompatibleFT2: {panMixerMono{ft2Pan[128]}, panMixerStereo{panning.CompatibleFT2}},
	panning.SoftBalance:   {panMixerMono{0.5}, panMixerStereo{panning.SoftBalance}},
}

func WithMixProfile(mixer PanMixer, profile panning.MixProfile) PanMixer {
	if profile.Tracker() {
		switch mixer.(type) {
		case *panMixerMono:
			return &profileMixers[profile].mono
		case *panMixerStereo:
			return &profileMixers[profile].stereo
		}
	}

	return mixer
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

// GetPanMixer returns the panning mixer that can generate a matrix
// based on input pan value
func GetPanMixer(channels int) PanMixer {
	switch channels {
	case 1:
		return PanMixerMono
	case 2:
		return PanMixerStereo
	case 4:
		return PanMixerQuad
	}

	return nil
}
