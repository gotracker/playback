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
	Swing       []float64
}

func (timing Timing) Extended() bool {
	return timing.Mode != TempoClassic || timing.Fraction != 0
}

func (timing Timing) TickFrames(rate, bpm, speed, row int, clock *TickClock) int {
	tempo := float64(bpm*TempoPrecision + timing.Fraction)
	units := float64(rate) * TempoPrecision
	switch timing.Mode {
	case TempoAlternative:
		return max(1, int(units/tempo))

	case TempoModern:
		rows := timing.RowsPerBeat
		if rows <= 0 {
			rows = 4
		}

		units *= 60
		if len(timing.Swing) != 0 {
			units *= timing.Swing[row%len(timing.Swing)]
		}

		return clock.frames(units, tempo*float64(max(1, speed))*float64(rows))

	default:
		return max(1, int(units*2.5/tempo))
	}
}
