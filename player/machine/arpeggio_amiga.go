package machine

import (
	"math"
	"sort"

	xmPeriod "github.com/gotracker/playback/format/xm/period"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
)

type amigaArpeggios struct{}

func (amigaArpeggios) mod(pc period.PeriodConverter[period.Amiga], base period.Amiga, shift int8, proTracker bool) (period.Amiga, float64) {
	key := sort.Search(120, func(key int) bool {
		return pc.GetPeriod(note.Normal(key)) <= base
	}) + int(shift)
	if proTracker {
		const wrap = 48 + 24
		if key == wrap {
			return base, float64(base) / (65536 * 4)
		}

		if key > wrap {
			key -= 37
		}
	}

	return pc.GetPeriod(note.Normal(min(key, 119))), 1
}

func (amigaArpeggios) xm(_ period.PeriodConverter[period.Amiga], pitch period.Amiga, shift int8, _, fine int, tuning float64) (period.Amiga, float64) {
	value := int(math.Round(float64(pitch) / tuning))
	key := sort.Search(120, func(key int) bool {
		return xmPeriod.AmigaPeriod(key, fine+64) <= value
	}) + int(shift)
	adjusted := xmPeriod.AmigaPeriod(key, fine)
	if key >= xmArpeggioCeiling {
		adjusted = max(adjusted, xmPeriod.AmigaPeriod(xmArpeggioCeiling, 0))
	}

	return period.Amiga(min(31999, adjusted)), 1 / tuning
}

func (amigaArpeggios) it(_ period.PeriodConverter[period.Amiga], pitch period.Amiga, shift int8, _ frequency.Frequency) (period.Amiga, float64) {
	ratio := itArpeggioRatio(shift)
	value := max(1, (int64(pitch)*65536+ratio/2)/ratio)
	return period.Amiga(value), 1
}
