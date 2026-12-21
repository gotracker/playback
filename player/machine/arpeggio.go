package machine

import (
	"math"
	"sort"

	xmPeriod "github.com/gotracker/playback/format/xm/period"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
)

func modArpeggioPitch[Pitch period.Period](pc period.PeriodConverter[Pitch], base Pitch, shift int8, proTracker bool) (Pitch, float64) {
	current := any(base).(period.Amiga)
	key := sort.Search(120, func(key int) bool {
		return any(pc.GetPeriod(note.Normal(key))).(period.Amiga) <= current
	}) + int(shift)
	if proTracker {
		const wrap = 48 + 24
		if key == wrap {
			return base, float64(current) / (65536 * 4)
		}

		if key > wrap {
			key -= 37
		}
	}

	return pc.GetPeriod(note.Normal(min(key, 119))), 1
}

func xmArpeggioPitch[Pitch period.Period](pc period.PeriodConverter[Pitch], base Pitch, shift int8, relative int, rate frequency.Frequency) (Pitch, float64) {
	if rate <= 0 || shift == 0 {
		return base, 1
	}

	const ceiling = 108 - 12
	tuning := float64(rate) / 8363
	fine := (int(math.Round(1536*math.Log2(tuning))) - relative*128) &^ 7
	switch pitch := any(base).(type) {
	case period.Linear:
		key := (int(pitch.Finetune)+31)/64 + int(shift) + relative
		if key >= ceiling && key*128+fine >= ceiling*128 {
			return pc.GetPeriod(note.Normal(ceiling)), 1 / tuning
		}

		return pc.GetPeriod(note.Normal(max(1, key-relative))), 1
	case period.Amiga:
		value := int(math.Round(float64(pitch) / tuning))
		key := sort.Search(120, func(key int) bool {
			return xmPeriod.AmigaPeriod(key, fine+64) <= value
		}) + int(shift)
		adjusted := xmPeriod.AmigaPeriod(key, fine)
		if key >= ceiling {
			adjusted = max(adjusted, xmPeriod.AmigaPeriod(ceiling, 0))
		}

		return any(period.Amiga(min(31999, adjusted))).(Pitch), 1 / tuning
	}

	return base, 1
}

func itArpeggioPitch[Pitch period.Period](pc period.PeriodConverter[Pitch], base Pitch, shift int8, rate frequency.Frequency) (Pitch, float64) {
	ratio := int64(math.Round(65536 * math.Exp2(float64(shift)/12)))
	switch pitch := any(base).(type) {
	case period.Hertz:
		value := (int64(pitch)*ratio + 32768) >> 16
		return any(period.Hertz(min(value, math.MaxInt32))).(Pitch), 1
	case period.Amiga:
		value := max(1, (int64(pitch)*65536+ratio/2)/ratio)
		return any(period.Amiga(value)).(Pitch), 1
	case period.Linear:
		shifted := any(pitch.Add(period.Delta(shift) * 64)).(Pitch)
		current := int64(math.Round(float64(pc.GetFrequency(base) * rate)))
		if current > 0 {
			hertz := (current*ratio + 32768) >> 16
			return shifted, float64(hertz) / float64(pc.GetFrequency(shifted)*rate)
		}

		return shifted, 1
	}

	return base, 1
}
