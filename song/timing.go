package song

const (
	TempoClassic = iota
	TempoAlternative
	TempoModern
)

const (
	MaxExtendedBPM = 1000
	TempoPrecision = 10000
)

type Timing struct {
	Mode        int
	Fraction    int
	RowsPerBeat int
	swing       []uint32
	swingTotal  uint64
}

func (timing *Timing) SetSwing(weights []uint32) {
	const unity = 1 << 24
	timing.swing = make([]uint32, len(weights))
	timing.swingTotal = 0
	for index, weight := range weights {
		weight = min(max(weight, unity/4), unity*4)
		timing.swing[index] = weight
		timing.swingTotal += uint64(weight)
	}
}

func (timing Timing) Extended() bool {
	return timing.Mode != TempoClassic || timing.Fraction != 0
}

func (timing Timing) TickFrames(rate, bpm, speed, row int, clock *TickClock) int {
	tempo := uint64(max(1, bpm))*TempoPrecision + uint64(timing.Fraction)
	units := uint64(rate) * TempoPrecision
	switch timing.Mode {
	case TempoAlternative:
		return max(1, int(units/tempo))

	case TempoModern:
		rows := timing.RowsPerBeat
		if rows <= 0 {
			rows = 4
		}

		units *= 60
		clock.setDivisor(tempo*uint64(max(1, speed))*uint64(rows), max(1, timing.swingTotal))
		if count := len(timing.swing); count != 0 {
			weight := uint64(timing.swing[row%count]) * uint64(count)
			units, clock.swingRemainder = scaleUnits(units, weight, clock.swingRemainder, timing.swingTotal)
		}

		return clock.frames(units)

	default:
		return max(1, int(units*5/(2*tempo)))
	}
}
