package period

import (
	"sort"

	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
)

type MODConverter struct {
	period.AmigaConverter
}

var modTuning = [16][12]period.Amiga{
	{1712, 1616, 1524, 1440, 1356, 1280, 1208, 1140, 1076, 1016, 960, 907},
	{1700, 1604, 1514, 1430, 1348, 1274, 1202, 1134, 1070, 1010, 954, 900},
	{1688, 1592, 1504, 1418, 1340, 1264, 1194, 1126, 1064, 1004, 948, 894},
	{1676, 1582, 1492, 1408, 1330, 1256, 1184, 1118, 1056, 996, 940, 888},
	{1664, 1570, 1482, 1398, 1320, 1246, 1176, 1110, 1048, 990, 934, 882},
	{1652, 1558, 1472, 1388, 1310, 1238, 1168, 1102, 1040, 982, 926, 874},
	{1640, 1548, 1460, 1378, 1302, 1228, 1160, 1094, 1032, 974, 920, 868},
	{1628, 1536, 1450, 1368, 1292, 1220, 1150, 1086, 1026, 968, 914, 862},
	{1814, 1712, 1616, 1524, 1440, 1356, 1280, 1208, 1140, 1076, 1016, 960},
	{1800, 1700, 1604, 1514, 1430, 1350, 1272, 1202, 1134, 1070, 1010, 954},
	{1788, 1688, 1592, 1504, 1418, 1340, 1264, 1194, 1126, 1064, 1004, 948},
	{1774, 1676, 1582, 1492, 1408, 1330, 1256, 1184, 1118, 1056, 996, 940},
	{1762, 1664, 1570, 1482, 1398, 1320, 1246, 1176, 1110, 1048, 988, 934},
	{1750, 1652, 1558, 1472, 1388, 1310, 1238, 1168, 1102, 1040, 982, 926},
	{1736, 1640, 1548, 1460, 1378, 1302, 1228, 1160, 1094, 1032, 974, 920},
	{1724, 1628, 1536, 1450, 1368, 1292, 1220, 1150, 1086, 1026, 968, 914},
}

func (conv MODConverter) GetPeriod(key note.Note) period.Amiga {
	return conv.GetPeriodAtRate(key, DefaultC4SampleRate)
}

func (conv MODConverter) GetPeriodAtRate(key note.Note, rate frequency.Frequency) period.Amiga {
	normal, ok := key.(note.Normal)
	if !ok {
		return 0
	}

	semi := note.Semitone(normal)
	fine := uint8(0)
	if rate != DefaultC4SampleRate {
		for idx := range uint8(16) {
			if rate == CalcFinetuneC4SampleRate(idx) {
				fine = idx ^ 8
				break
			}
		}
	}

	octave := semi.Octave() + 1
	value := (modTuning[fine][semi.Key()] << 5) >> octave
	if fine == 0 && octave >= 2 && octave <= 8 {
		switch octave {
		case 2:
			if semi.Key() == 11 {
				return 7248
			}

		case 6:
			return [...]period.Amiga{214, 202, 190, 180, 170, 160, 151, 143, 135, 127, 120, 113}[semi.Key()] * 4
		case 7:
			return [...]period.Amiga{107, 101, 95, 90, 85, 80, 75, 71, 67, 63, 60, 56}[semi.Key()] * 4
		}

		value &^= 3
	}

	return value.Clamp(conv.MinPeriod, conv.MaxPeriod)
}

func (conv MODConverter) GetFrequency(pitch period.Amiga) frequency.Frequency {
	if pitch == 0 {
		return 0
	}

	const palClock = 3546895
	return frequency.Frequency(palClock*4*16/int(pitch)) / 16
}

func (conv MODConverter) GetSamplerAdd(pitch period.Amiga, _ frequency.Frequency, rate frequency.Frequency) float64 {
	return float64(conv.GetFrequency(pitch) / rate)
}

func (conv MODConverter) PortaUp(pitch period.Amiga, delta period.Delta) (period.Amiga, error) {
	return conv.AmigaConverter.PortaUp(pitch, delta*2)
}

func (conv MODConverter) PortaDown(pitch period.Amiga, delta period.Delta) (period.Amiga, error) {
	return conv.AmigaConverter.PortaDown(pitch, delta*2)
}

func (conv MODConverter) PortaToNote(pitch period.Amiga, delta period.Delta, target period.Amiga) (period.Amiga, error) {
	return conv.AmigaConverter.PortaToNote(pitch, delta*2, target)
}

func (conv MODConverter) MODArpeggio(base period.Amiga, shift int8, rate frequency.Frequency, proTracker bool) period.Amiga {
	key := sort.Search(120, func(key int) bool {
		return conv.GetPeriodAtRate(note.Normal(key), rate) <= base
	}) + int(shift)
	if proTracker {
		if key == 72 {
			return 65536
		}

		if key > 72 {
			key -= 37
		}
	}

	return conv.GetPeriodAtRate(note.Normal(min(key, 119)), rate)
}
