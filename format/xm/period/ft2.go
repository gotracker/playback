package period

import (
	"math"
	"sort"

	xmSystem "github.com/gotracker/playback/format/xm/system"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
)

const (
	linearOctave = xmSystem.SlideFinesPerOctave
	linearOrigin = 11 * linearOctave
)

var linearTable = func() [linearOctave]uint32 {
	var table [linearOctave]uint32
	for index := range table {
		table[index] = uint32(64 * xmSystem.DefaultC4SampleRate * math.Exp2(-float64(index)/linearOctave))
	}
	return table
}()

type FT2[Pitch period.Period] struct {
	period.PeriodConverter[Pitch]
	FullFinetune bool
}

func (converter FT2[Pitch]) GetPeriod(key note.Note) Pitch {
	normal, ok := key.(note.Normal)
	if !ok {
		var empty Pitch
		return empty
	}

	return converter.GetPeriodWithFinetune(int(normal), 0)
}

func (converter FT2[Pitch]) GetPeriodWithFinetune(key int, fine note.Finetune) Pitch {
	var empty Pitch
	if key < -1 || key > 118 {
		return empty
	}

	if !converter.FullFinetune {
		fine &^= 7
	}

	key = max(key, 0)
	switch any(empty).(type) {
	case period.Amiga:
		return any(period.Amiga(AmigaPeriod(key, int(fine)))).(Pitch)
	case period.Linear:
		pitch := note.Finetune((key+12)*xmSystem.SlideFinesPerNote) + fine/2
		return any(period.Linear{Finetune: pitch}).(Pitch)
	default:
		panic("unsupported XM period")
	}
}

func (converter FT2[Pitch]) Arpeggio(base Pitch, shift int8, fine note.Finetune) Pitch {
	if shift == 0 || base.IsInvalid() {
		return base
	}

	const ceiling = 96
	key := sort.Search(ceiling+1, func(key int) bool {
		midpoint := converter.GetPeriodWithFinetune(key, fine+64)
		switch value := any(base).(type) {
		case period.Amiga:
			return any(midpoint).(period.Amiga) <= value
		case period.Linear:
			return any(midpoint).(period.Linear).Finetune >= value.Finetune
		default:
			panic("unsupported XM period")
		}
	}) + int(shift)
	if key > ceiling || key == ceiling && fine >= 0 {
		return converter.GetPeriodWithFinetune(ceiling, 0)
	}

	return converter.GetPeriodWithFinetune(key, fine)
}

func (converter FT2[Pitch]) GetFrequency(pitch Pitch) frequency.Frequency {
	if pitch.IsInvalid() {
		return 0
	}

	const unitsPerHz = 16
	switch value := any(pitch).(type) {
	case period.Amiga:
		return frequency.Frequency(int(xmSystem.XMBaseClock*unitsPerHz)/int(value)) / unitsPerHz
	case period.Linear:
		position := max(linearOrigin-int(value.Finetune), 1)
		return frequency.Frequency((linearTable[position%linearOctave]*unitsPerHz)>>(position/linearOctave)) / unitsPerHz
	default:
		panic("unsupported XM period")
	}
}

func (converter FT2[Pitch]) GetSamplerAdd(pitch Pitch, _, outputRate frequency.Frequency) float64 {
	return float64(converter.GetFrequency(pitch) / outputRate)
}

func AmigaPeriod(key, fine int) int {
	grid := [...]int{
		907, 900, 894, 887, 881, 875, 868, 862, 856, 850, 844, 838, 832, 826, 820, 814,
		808, 802, 796, 791, 785, 779, 774, 768, 762, 757, 752, 746, 741, 736, 730, 725,
		720, 715, 709, 704, 699, 694, 689, 684, 678, 675, 670, 665, 660, 655, 651, 646,
		640, 636, 632, 628, 623, 619, 614, 610, 604, 601, 597, 592, 588, 584, 580, 575,
		570, 567, 563, 559, 555, 551, 547, 543, 538, 535, 532, 528, 524, 520, 516, 513,
		508, 505, 502, 498, 494, 491, 487, 484, 480, 477, 474, 470, 467, 463, 460, 457,
		453, 450, 447, 443, 440, 437, 434, 431,
	}

	idx := (key%12+1)*8 + (fine >> 4)
	frac := fine & 15
	first, last := grid[min(max(idx, 0), 103)], grid[min(max(idx+1, 0), 103)]
	return ((first*(16-frac) + last*frac) * 2) >> (key / 12)
}
