package period

import (
	"math"

	itSystem "github.com/gotracker/playback/format/it/system"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/internal/itpitch"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/system"
)

type LegacyLinearConverter struct {
	ModPlug bool
}

func (LegacyLinearConverter) GetSystem() system.System {
	return itSystem.ITSystem
}

func (LegacyLinearConverter) GetPeriod(key note.Note) period.Amiga {
	return TunedConverter.GetPeriod(key)
}

func (LegacyLinearConverter) GetFrequency(pitch period.Amiga) frequency.Frequency {
	return TunedConverter.GetFrequency(pitch)
}

func (LegacyLinearConverter) GetSamplerAdd(pitch period.Amiga, rate, outputRate frequency.Frequency) float64 {
	if pitch == 0 {
		return 0
	}

	if rate <= 0 {
		rate = itSystem.DefaultC5SampleRate
	}

	const unitsPerHz = 16
	hz := uint64(rate) * (1712 * unitsPerHz) / uint64(pitch)
	return float64(hz) / unitsPerHz / float64(outputRate)
}

func (LegacyLinearConverter) AddDelta(pitch period.Amiga, delta period.Delta) (period.Amiga, error) {
	return slideLegacyLinear(pitch, int64(delta)), nil
}

func (LegacyLinearConverter) PortaUp(pitch period.Amiga, delta period.Delta) (period.Amiga, error) {
	return slideLegacyLinear(pitch, int64(delta)), nil
}

func (LegacyLinearConverter) PortaDown(pitch period.Amiga, delta period.Delta) (period.Amiga, error) {
	return slideLegacyLinear(pitch, -int64(delta)), nil
}

func (LegacyLinearConverter) PortaToNote(pitch period.Amiga, delta period.Delta, target period.Amiga) (period.Amiga, error) {
	if pitch == 0 || target == 0 || pitch == target {
		return pitch, nil
	}

	if pitch > target {
		return max(target, slideLegacyLinear(pitch, int64(delta))), nil
	}

	return min(target, slideLegacyLinear(pitch, -int64(delta))), nil
}

func (LegacyLinearConverter) GetMaxPeriod() period.Amiga { return math.MaxInt32 }

func slideLegacyLinear(pitch period.Amiga, delta int64) period.Amiga {
	return period.Amiga(slideLinear(int64(pitch), -delta, int64(LegacyLinearConverter{}.GetMaxPeriod())))
}

func slideLinear(pitch, delta, limit int64) int64 {
	if pitch == 0 || delta == 0 {
		return pitch
	}

	direction := int64(1)
	if delta < 0 {
		direction = -1
		delta = -delta
	}

	value := pitch
	if delta < 16 {
		ratio := itpitch.FineFixed(int(direction * delta))
		if direction < 0 {
			switch delta {
			case 11:
				ratio = 64888
			case 15:
				ratio = 64645
			}
		}

		value = (value*ratio + 32768) >> 16
	} else {
		for steps := delta / 4; steps > 0 && value > 0 && value <= limit; {
			count := min(steps, 255)
			ratio := itpitch.CoarseFixed(int(direction * count))
			value = (value*ratio + 32768) >> 16
			steps -= count
		}
	}

	if value == pitch {
		value += direction
	}

	return min(max(value, 1), limit)
}
