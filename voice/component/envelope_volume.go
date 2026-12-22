package component

import (
	"github.com/gotracker/playback/util"
	"github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/types"
)

// VolumeEnvelope is an amplitude modulation envelope
type VolumeEnvelope[TVolume types.Volume] struct {
	baseEnvelope[TVolume, TVolume]
}

func (e *VolumeEnvelope[TVolume]) Setup(settings EnvelopeSettings[TVolume, TVolume]) {
	if e.updater == nil {
		e.updater = func(start, end TVolume, fraction float64) TVolume {
			return util.Lerp(fraction, start, end)
		}
	}

	e.baseEnvelope.Setup(settings)
}

func (e VolumeEnvelope[TVolume]) Clone(onFinished voice.Callback) VolumeEnvelope[TVolume] {
	return VolumeEnvelope[TVolume]{e.baseEnvelope.Clone(onFinished)}
}
