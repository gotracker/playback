package voice

import (
	"math"

	itPeriod "github.com/gotracker/playback/format/it/period"
	itSystem "github.com/gotracker/playback/format/it/system"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/internal/itpitch"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
)

type pitchEnvelope[Pitch Period] = func(Pitch, int, frequency.Frequency) (Pitch, float64)

func pitchEnvelopeFor[Pitch Period]() pitchEnvelope[Pitch] {
	for _, candidate := range [...]any{linearEnvelope, hertzEnvelope, amigaEnvelope} {
		if shift, ok := candidate.(pitchEnvelope[Pitch]); ok {
			return shift
		}
	}

	return func(base Pitch, _ int, _ frequency.Frequency) (Pitch, float64) { return base, 1 }
}

func linearEnvelope(pitch period.Linear, modifier int, rate frequency.Frequency) (period.Linear, float64) {
	shifted := pitch.Add(period.Delta(modifier * 4))
	if pitch.IsInvalid() || rate <= 0 {
		return shifted, 1
	}

	const steps = itSystem.SlideFinesPerNote
	if pitch.Finetune%steps == 0 && pitch.Finetune/steps < 120 {
		key := note.Normal(pitch.Finetune / steps)
		hz := itPeriod.HertzConverter{}.GetPeriodAtRate(key, rate)
		target, _ := hertzEnvelope(hz, modifier, rate)
		return shifted, float64(target) / itPeriod.LinearConverter.GetSamplerAdd(shifted, rate, 1)
	}

	if below := int(pitch.Finetune) + modifier*4 - int(shifted.Finetune); below < 0 {
		return shifted, math.Exp2(float64(below) / itSystem.SlideFinesPerOctave)
	}

	return shifted, 1
}

func hertzEnvelope(pitch period.Hertz, modifier int, _ frequency.Frequency) (period.Hertz, float64) {
	ratio := itpitch.CoarseFixed(modifier)
	return period.Hertz(min(int64(pitch)*ratio>>16, math.MaxInt32)), 1
}

func amigaEnvelope(pitch period.Amiga, modifier int, _ frequency.Frequency) (period.Amiga, float64) {
	if pitch == 0 {
		return 0, 1
	}

	ratio := itpitch.CoarseFixed(-modifier)
	return period.Amiga(min(max(int64(pitch)*ratio>>16, 1), math.MaxUint16)), 1
}
