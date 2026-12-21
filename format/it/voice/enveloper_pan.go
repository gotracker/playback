package voice

import (
	itPanning "github.com/gotracker/playback/format/it/panning"
)

// == PanEnveloper ==

func (v *itVoice[TPeriod]) EnablePanEnvelope(enabled bool) error {
	if err := v.panEnv.SetEnabled(enabled); err != nil {
		return err
	}

	return v.updateFinal()
}

func (v itVoice[TPeriod]) IsPanEnvelopeEnabled() bool {
	return v.panEnv.IsEnabled()
}

func (v itVoice[TPeriod]) GetCurrentPanEnvelope() itPanning.Panning {
	return v.panEnv.AppliedValue(itPanning.DefaultPanning)
}

func (v *itVoice[TPeriod]) SetPanEnvelopePosition(pos int) error {
	doneCB, err := v.panEnv.SetEnvelopePosition(pos)
	if err != nil {
		return err
	}

	if doneCB != nil {
		doneCB(v)
	}

	return nil
}

func (v itVoice[TPeriod]) GetPanEnvelopePosition() int {
	return v.panEnv.GetEnvelopePosition()
}
