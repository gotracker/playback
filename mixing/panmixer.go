package mixing

import "github.com/gotracker/playback/mixing/panning"

// PanMixer is a mixer that's specialized for mixing multichannel audio content
type PanMixer interface {
	GetMixingMatrix(pan panning.Position, stereoSeparation float32) panning.PanMixer
	NumChannels() int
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
