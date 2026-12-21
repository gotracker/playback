package period

import (
	"math"

	itSystem "github.com/gotracker/playback/format/it/system"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/system"
)

const slideClock = 1712 * itSystem.DefaultC5SampleRate

var semitoneRatios = [...]uint64{65536, 69433, 73562, 77936, 82570, 87480, 92682, 98193, 104032, 110218, 116772, 123715}

type HertzConverter struct{}

func (HertzConverter) GetSystem() system.System {
	return itSystem.ITSystem
}

func (converter HertzConverter) GetPeriod(key note.Note) period.Hertz {
	return converter.GetPeriodAtRate(key, itSystem.DefaultC5SampleRate)
}

func (HertzConverter) GetPeriodAtRate(key note.Note, rate frequency.Frequency) period.Hertz {
	normal, ok := key.(note.Normal)
	if !ok || normal >= 120 {
		return 0
	}

	if rate <= 0 {
		rate = itSystem.DefaultC5SampleRate
	}

	semi := note.Semitone(normal)
	hz := uint64(rate) * semitoneRatios[semi.Key()] << semi.Octave() / (65536 << 5)
	return period.Hertz(min(hz, math.MaxInt32))
}

func (HertzConverter) GetFrequency(pitch period.Hertz) frequency.Frequency {
	return frequency.Frequency(pitch)
}

func (HertzConverter) GetSamplerAdd(pitch period.Hertz, _, outputRate frequency.Frequency) float64 {
	return float64(pitch) / float64(outputRate)
}

func (HertzConverter) AddDelta(pitch period.Hertz, delta period.Delta) (period.Hertz, error) {
	return slideHertz(pitch, int64(delta), false), nil
}

func (HertzConverter) PortaUp(pitch period.Hertz, delta period.Delta) (period.Hertz, error) {
	return slideHertz(pitch, int64(delta), false), nil
}

func (HertzConverter) PortaDown(pitch period.Hertz, delta period.Delta) (period.Hertz, error) {
	return slideHertz(pitch, -int64(delta), false), nil
}

func (HertzConverter) PortaToNote(pitch period.Hertz, delta period.Delta, target period.Hertz) (period.Hertz, error) {
	if pitch == 0 || target == 0 || pitch == target {
		return pitch, nil
	}

	if pitch < target {
		return min(target, slideHertz(pitch, int64(delta), true)), nil
	}

	return max(target, slideHertz(pitch, -int64(delta), true)), nil
}

func slideHertz(pitch period.Hertz, amount int64, tonePorta bool) period.Hertz {
	if pitch == 0 || amount == 0 {
		return pitch
	}

	divisor := slideClock - int64(pitch)*amount
	if divisor <= 0 {
		if tonePorta {
			return math.MaxInt32
		}

		return 0
	}

	return period.Hertz(min(max(slideClock*int64(pitch)/divisor, 1), math.MaxInt32))
}
