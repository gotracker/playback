package load

import (
	"math"

	"github.com/gotracker/playback/song"
)

const (
	medHexVolume  = 0x10
	medEightTrack = 0x40
	medBeatMask   = 0x1f
	medBPMMode    = 0x20
	medMixer      = 0x80
)

func medBPM(tempo int, flags, flags2 byte) int {
	return int(math.Round(medTempo(tempo, flags, flags2)))
}

func medInitialTempo(header []byte) (int, song.Timing) {
	flags, flags2 := header[263], header[264]
	value := medTempo(medWord(header[260:]), flags, flags2)
	fixed := int(math.Round(min(value, song.MaxExtendedBPM) * song.TempoPrecision))
	timing := song.Timing{Fraction: fixed % song.TempoPrecision}
	if flags2&medBPMMode != 0 {
		timing.RowsPerBeat = int(flags2&medBeatMask) + 1
	}

	return fixed / song.TempoPrecision, timing
}

func medTempo(tempo int, flags, flags2 byte) float64 {
	const (
		palClock    = 1773447
		periodTicks = 14500
		spdScale    = 0.264
	)

	switch {
	case flags&medEightTrack != 0 && tempo > 0:
		rates := [...]int{179, 164, 152, 141, 131, 123, 116, 110, 104, 99}
		return float64(rates[min(tempo, len(rates))-1])

	case flags&medEightTrack == 0 && flags2&medBPMMode != 0:
		if tempo < 7 {
			return 111.5
		}

		rows := int(flags2&medBeatMask) + 1
		return float64(tempo*rows) / 4

	case flags2&medMixer != 0 && tempo < 8:
		return 157.86

	case flags2&medMixer == 0 && tempo > 0 && tempo <= 10:
		return 6.0 * palClock / periodTicks / float64(tempo)

	default:
		return float64(tempo) / spdScale
	}
}
