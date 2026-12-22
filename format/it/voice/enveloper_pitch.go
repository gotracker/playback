package voice

import (
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/period"
)

// == PitchEnveloper ==

func (v *itVoice[TPeriod]) EnablePitchEnvelope(enabled bool) error {
	if v.pitchAndFilterEnvShared && v.filterEnvActive {
		return v.EnableFilterEnvelope(enabled)
	}

	if err := v.pitchEnv.SetEnabled(enabled); err != nil {
		return err
	}

	return v.updateFinal()
}

func (v itVoice[TPeriod]) IsPitchEnvelopeEnabled() bool {
	if v.pitchAndFilterEnvShared && v.filterEnvActive {
		return false
	}

	return v.pitchEnv.IsEnabled()
}

func (v itVoice[TPeriod]) GetCurrentPitchEnvelope() period.Delta {
	if v.pitchAndFilterEnvShared && v.filterEnvActive {
		return 0
	}

	return -period.Delta(v.pitchEnv.AppliedValue(0) / 8)
}

func (v *itVoice[TPeriod]) applyPitchEnvelope(base TPeriod) (TPeriod, float64) {
	modifier := min(max(v.pitchEnv.AppliedValue(0), -255), 255)
	if modifier == 0 || v.pitchAndFilterEnvShared && v.filterEnvActive {
		return base, 1
	}

	var rate frequency.Frequency
	if v.inst != nil {
		rate = v.inst.SampleRate
	}

	return v.shiftPitch(base, modifier, rate)
}

func (v *itVoice[TPeriod]) SetPitchEnvelopePosition(pos int) error {
	if !v.pitchAndFilterEnvShared || !v.filterEnvActive {
		doneCB, err := v.pitchEnv.SetEnvelopePosition(pos)
		if err != nil {
			return err
		}

		if doneCB != nil {
			doneCB(v)
		}
	}

	return nil
}

func (v itVoice[TPeriod]) GetPitchEnvelopePosition() int {
	return v.pitchEnv.GetEnvelopePosition()
}
