package machine

import (
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/period"
)

type unchangedArpeggios[Pitch period.Period] struct{}

func (unchangedArpeggios[Pitch]) mod(_ period.PeriodConverter[Pitch], base Pitch, _ int8, _ bool) (Pitch, float64) {
	return base, 1
}

func (unchangedArpeggios[Pitch]) xm(_ period.PeriodConverter[Pitch], base Pitch, _ int8, _, _ int, _ float64) (Pitch, float64) {
	return base, 1
}

func (unchangedArpeggios[Pitch]) it(_ period.PeriodConverter[Pitch], base Pitch, _ int8, _ frequency.Frequency) (Pitch, float64) {
	return base, 1
}
