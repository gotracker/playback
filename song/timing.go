package song

const (
	TempoClassic = iota
	TempoAlternative
	TempoModern
)

const MaxExtendedBPM = 1000

type Timing struct {
	Mode        int
	Fraction    float64
	RowsPerBeat int
	Swing       []float64
}

func (timing Timing) Extended() bool {
	return timing.Mode != TempoClassic || timing.Fraction != 0
}

func (timing Timing) TickFrames(rate, bpm, speed, row int, residual *float64) int {
	tempo := float64(bpm) + timing.Fraction
	switch timing.Mode {
	case TempoAlternative:
		return max(1, int(float64(rate)/tempo))

	case TempoModern:
		rows := timing.RowsPerBeat
		if rows <= 0 {
			rows = 4
		}

		frames := float64(rate) * 60 / (tempo * float64(max(1, speed)) * float64(rows))
		if len(timing.Swing) != 0 {
			frames *= timing.Swing[row%len(timing.Swing)]
		}

		frames += *residual
		count := max(1, int(frames))
		*residual = max(0, frames-float64(count))
		return count

	default:
		return max(1, int(float64(rate)*2.5/tempo))
	}
}
