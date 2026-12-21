package voice

import (
	itVolume "github.com/gotracker/playback/format/it/volume"
)

// == VolumeEnveloper ==

func (v *itVoice[TPeriod]) EnableVolumeEnvelope(enabled bool) error {
	if err := v.volEnv.SetEnabled(enabled); err != nil {
		return err
	}

	return v.updateFinal()
}

func (v itVoice[TPeriod]) IsVolumeEnvelopeEnabled() bool {
	return v.volEnv.IsEnabled()
}

func (v itVoice[TPeriod]) GetCurrentVolumeEnvelope() itVolume.Volume {
	return itVolume.Volume(v.volEnv.AppliedValue(256) / 4)
}

func (v *itVoice[TPeriod]) SetVolumeEnvelopePosition(pos int) error {
	doneCB, err := v.volEnv.SetEnvelopePosition(pos)
	if err != nil {
		return err
	}

	if doneCB != nil {
		doneCB(v)
	}

	return nil
}

func (v itVoice[TPeriod]) GetVolumeEnvelopePosition() int {
	return v.volEnv.GetEnvelopePosition()
}
