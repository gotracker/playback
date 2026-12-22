package machine

import (
	"math"

	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
)

type linearArpeggios struct {
	unchangedArpeggios[period.Linear]
}

func (linearArpeggios) xm(pc period.PeriodConverter[period.Linear], pitch period.Linear, shift int8, relative, fine int, tuning float64) (period.Linear, float64) {
	key := (int(pitch.Finetune)+31)/64 + int(shift) + relative
	if key >= xmArpeggioCeiling && key*128+fine >= xmArpeggioCeiling*128 {
		return pc.GetPeriod(note.Normal(xmArpeggioCeiling)), 1 / tuning
	}

	return pc.GetPeriod(note.Normal(max(1, key-relative))), 1
}

func (linearArpeggios) it(pc period.PeriodConverter[period.Linear], pitch period.Linear, shift int8, rate frequency.Frequency) (period.Linear, float64) {
	shifted := pitch.Add(period.Delta(shift) * 64)
	current := int64(math.Round(float64(pc.GetFrequency(pitch) * rate)))
	if current > 0 {
		hertz := (current*itArpeggioRatio(shift) + 32768) >> 16
		return shifted, float64(hertz) / float64(pc.GetFrequency(shifted)*rate)
	}

	return shifted, 1
}
