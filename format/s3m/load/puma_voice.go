package load

import (
	"math"

	modPeriod "github.com/gotracker/playback/format/s3m/period"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
)

type pumaVoice struct {
	volume, pitch pumaProgram
	key, level    int
	porta, slide  int
	wave, step    int
	low, high     int
	active        bool
}

func (voice *pumaVoice) begin(module *pumaModule, track []byte, event [3]byte) uint16 {
	instrument := event[1] & 31
	if instrument != 0 {
		instrument = (instrument + track[1]) & 31
	}

	if event[0] != 0 {
		voice.key = (int(event[0])+int(int8(track[2])))/2 - 1
		voice.porta, voice.slide = 0, 0
		voice.active = false
	}

	if instrument != 0 && int(instrument) <= len(module.scripts) && voice.key >= 0 && voice.key < 108 {
		programs := module.scripts[instrument-1]
		voice.volume = pumaProgram{code: programs[0], value: 64}
		voice.pitch = pumaProgram{code: programs[1]}
		voice.active, voice.level, voice.step = true, 64, 0
	}

	switch event[1] >> 5 {
	case 1:
		voice.level = min(int(event[2]), 64)
		return 0xc00 | uint16(event[2])
	case 2:
		voice.porta = int(event[2])
	case 3:
		voice.porta = -int(event[2])
	}

	if voice.porta > 0 {
		return 0x200 | uint16(voice.porta)
	}

	if voice.porta < 0 {
		return 0x100 | uint16(-voice.porta)
	}

	return 0
}

func (voice *pumaVoice) next(previous byte, attack bool) futureTick {
	if voice.active {
		if voice.step != 0 {
			voice.wave = min(voice.high, max(voice.low, voice.wave+voice.step))
			if voice.wave == voice.low || voice.wave == voice.high {
				voice.step = -voice.step
			}
		}

		voice.volume.tick(voice, true)
		voice.pitch.tick(voice, false)
	}

	if !voice.active {
		return futureTick{change: previous != 0}
	}

	converter := modPeriod.MODConverter{AmigaConverter: period.AmigaConverter{MinPeriod: futureMinPeriod, MaxPeriod: futureMaxPeriod}}
	base := int(converter.GetPeriod(note.Normal(voice.key)))
	voice.slide = min(futureMaxPeriod-base, max(futureMinPeriod-base, voice.slide+4*voice.porta))
	pitch := base + voice.slide
	if voice.pitch.transpose {
		pitch = int(math.Round(float64(pitch) * math.Exp2(-float64(voice.pitch.value)/24)))
	} else {
		pitch += 4 * voice.pitch.value
	}

	sample := byte(voice.wave + 1)
	return futureTick{
		key:    byte(voice.key),
		pitch:  period.Amiga(min(futureMaxPeriod, max(futureMinPeriod, pitch))),
		volume: byte(max(0, voice.level+voice.volume.value-64)),
		sample: sample,
		change: attack || previous != sample,
		swap:   !attack && previous != 0 && previous != sample,
	}
}
