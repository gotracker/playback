package machine

import (
	"math"

	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/period"
)

type hertzArpeggios struct {
	unchangedArpeggios[period.Hertz]
}

func (hertzArpeggios) it(_ period.PeriodConverter[period.Hertz], pitch period.Hertz, shift int8, _ frequency.Frequency) (period.Hertz, float64) {
	value := (int64(pitch)*itArpeggioRatio(shift) + 32768) >> 16
	return period.Hertz(min(value, math.MaxInt32)), 1
}
