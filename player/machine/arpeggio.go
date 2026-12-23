package machine

import (
	"math"

	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/period"
)

type arpeggios[Pitch period.Period] interface {
	mod(period.PeriodConverter[Pitch], Pitch, int8, bool) (Pitch, float64)
	xm(period.PeriodConverter[Pitch], Pitch, int8, int, int, float64) (Pitch, float64)
	it(period.PeriodConverter[Pitch], Pitch, int8, frequency.Frequency) (Pitch, float64)
}

func arpeggiosFor[Pitch period.Period]() arpeggios[Pitch] {
	for _, candidate := range [...]any{amigaArpeggios{}, linearArpeggios{}, hertzArpeggios{}} {
		if ops, ok := candidate.(arpeggios[Pitch]); ok {
			return ops
		}
	}
	return unchangedArpeggios[Pitch]{}
}

func xmArpeggioPitch[Pitch period.Period](ops arpeggios[Pitch], pc period.PeriodConverter[Pitch], base Pitch, shift int8, relative int, rate frequency.Frequency) (Pitch, float64) {
	if rate <= 0 || shift == 0 {
		return base, 1
	}

	tuning := float64(rate) / 8363
	fine := (int(math.Round(1536*math.Log2(tuning))) - relative*128) &^ 7
	return ops.xm(pc, base, shift, relative, fine, tuning)
}

const xmArpeggioCeiling = 108 - 12

func itArpeggioRatio(shift int8) int64 {
	return int64(math.Round(65536 * math.Exp2(float64(shift)/12)))
}
