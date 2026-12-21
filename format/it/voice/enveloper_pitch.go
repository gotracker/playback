package voice

import (
	"math"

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

func (v *itVoice[TPeriod]) applyPitchEnvelope(base TPeriod) TPeriod {
	modifier := min(max(v.pitchEnv.AppliedValue(0), -255), 255)
	if modifier == 0 || v.pitchAndFilterEnvShared && v.filterEnvActive {
		return base
	}

	switch pitch := any(base).(type) {
	case period.Linear:
		return any(pitch.Add(period.Delta(modifier * 4))).(TPeriod)
	case period.Hertz:
		ratio := int64(math.Round(65536 * math.Exp2(float64(modifier)/192)))
		return any(period.Hertz(min(int64(pitch)*ratio>>16, math.MaxInt32))).(TPeriod)
	case period.Amiga:
		if pitch != 0 {
			ratio := int64(math.Round(65536 * math.Exp2(-float64(modifier)/192)))
			pitch = period.Amiga(min(max(int64(pitch)*ratio>>16, 1), math.MaxUint16))
		}

		return any(pitch).(TPeriod)
	}

	return base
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
