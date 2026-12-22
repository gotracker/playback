package voice

import (
	"math"

	itPeriod "github.com/gotracker/playback/format/it/period"
	itSystem "github.com/gotracker/playback/format/it/system"
	"github.com/gotracker/playback/note"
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

	switch pitch := any(base).(type) {
	case period.Linear:
		shifted := pitch.Add(period.Delta(modifier * 4))
		correction := 1.0
		if !pitch.IsInvalid() && v.inst != nil && v.inst.SampleRate > 0 {
			const steps = itSystem.SlideFinesPerNote
			if pitch.Finetune%steps == 0 && pitch.Finetune/steps < 120 {
				key := note.Normal(pitch.Finetune / steps)
				hz := itPeriod.HertzConverter{}.GetPeriodAtRate(key, v.inst.SampleRate)
				target := envelopeFrequency(hz, modifier)
				correction = float64(target) / itPeriod.LinearConverter.GetSamplerAdd(shifted, v.inst.SampleRate, 1)
			} else if below := int(pitch.Finetune) + modifier*4 - int(shifted.Finetune); below < 0 {
				correction = math.Exp2(float64(below) / itSystem.SlideFinesPerOctave)
			}
		}

		return any(shifted).(TPeriod), correction
	case period.Hertz:
		return any(envelopeFrequency(pitch, modifier)).(TPeriod), 1
	case period.Amiga:
		if pitch != 0 {
			ratio := int64(math.Round(65536 * math.Exp2(-float64(modifier)/192)))
			pitch = period.Amiga(min(max(int64(pitch)*ratio>>16, 1), math.MaxUint16))
		}

		return any(pitch).(TPeriod), 1
	}

	return base, 1
}

func envelopeFrequency(pitch period.Hertz, modifier int) period.Hertz {
	ratio := int64(math.Round(65536 * math.Exp2(float64(modifier)/192)))
	return period.Hertz(min(int64(pitch)*ratio>>16, math.MaxInt32))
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
