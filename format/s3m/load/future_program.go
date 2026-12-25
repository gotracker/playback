package load

import (
	modPeriod "github.com/gotracker/playback/format/s3m/period"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
)

const (
	futureLoop       = 0xe0
	futureEnd        = 0xe1
	futureSetWave    = 0xe2
	futureVibrato    = 0xe3
	futureSwapWave   = 0xe4
	futureSequence   = 0xe7
	futureHold       = 0xe8
	futureSubSample  = 0xe9
	futureBend       = 0xea
	futureMaxJumps   = 12
	futureVolumeHead = 5
	futureMinPeriod  = 113 * 4
	futureMaxPeriod  = 3424 * 4
)

type futureVoice struct {
	active, swap             bool
	transpose                byte
	key, pitch, wave, volume byte
	freqBase, freqPos        int
	freqWait, literals       int
	volBase, volPos          int
	volWait, volSpeed        int
	vibSpeed, vibDepth       int
	vibDelay, vibValue       int
	vibRising                bool
	pitchStep, volStep       int
	pitchLeft, volLeft       byte
	pitchPhase, volPhase     bool
	periodAdd                int
	porta, portaAdd          int
	portaPhase               bool
}

func (voice *futureVoice) beginRow(module *futureModule, cell, entry []byte, first bool) bool {
	attack := cell[0] != 0 && cell[0] != futureBreak
	if attack {
		instrument := int(cell[1]&63) + int(int8(entry[2]))
		voice.start(module, (cell[0]+entry[1])&127, instrument)
	} else if first {
		voice.key = (voice.key + entry[1] - voice.transpose) & 127
	}

	voice.transpose = entry[1]
	if cell[1]&0xc0 == 0 {
		return attack
	}

	voice.porta = 0
	if cell[1]&0x80 != 0 && len(cell) >= 4 {
		voice.porta = int(cell[3] & 31)
		if !module.fc14 {
			voice.porta *= 2
		}

		if cell[3] > 31 {
			voice.porta = -voice.porta
		}
	}

	return attack
}

func (voice *futureVoice) event(module *futureModule, bank []futureSample, previous byte, attack bool) futureTick {
	var event futureTick
	if voice.active {
		key, pitch := voice.tick(module)
		if int(voice.wave) < len(bank) && len(bank[voice.wave].pcm) != 0 {
			event.key, event.pitch, event.volume = byte(key), pitch, voice.volume
			event.sample = voice.wave + 1
		}
	}

	event.change = event.sample != previous || attack
	event.swap = event.change && !attack && previous != 0 && voice.swap
	return event
}

func (voice *futureVoice) start(module *futureModule, key byte, instrument int) {
	*voice = futureVoice{key: key, volume: 64}
	if instrument < 0 || instrument >= len(module.volume)/futureBlockSize {
		return
	}

	voice.active = true
	voice.volBase = instrument * futureBlockSize
	voice.volPos = voice.volBase + futureVolumeHead
	header := module.volume[voice.volBase:]
	voice.volSpeed = int(header[0])
	if voice.volSpeed == 0 {
		voice.volSpeed = 255
	}

	voice.vibSpeed, voice.vibDepth = int(header[2]), int(header[3])
	voice.vibDelay, voice.vibValue = int(header[4]), voice.vibDepth
	voice.freqBase = int(header[1]) * futureBlockSize
	voice.freqPos = voice.freqBase
	if voice.freqBase < len(module.frequency) {
		program := module.frequency[voice.freqBase:]
		voice.wave = program[1]
		if module.fc14 && program[0] == futureSubSample {
			voice.wave = futureSubBase + program[1]*futureSubCount + program[2]
		}
	}
}

func (voice *futureVoice) frequencyTick(module *futureModule) {
	voice.swap = false
	if voice.freqWait > 0 {
		voice.freqWait--
		return
	}

	program := module.frequency
	for range futureMaxJumps {
		if voice.freqPos >= len(program) {
			return
		}

		command := program[voice.freqPos]
		voice.freqPos++
		if voice.literals > 0 {
			voice.literals--
			voice.pitch = command
			return
		}

		args := program[voice.freqPos:]
		switch command {
		case futureEnd:
			voice.freqPos = len(program)
			return

		case futureLoop, futureSequence, futureHold:
			if len(args) == 0 {
				return
			}

			switch command {
			case futureLoop:
				voice.freqPos = voice.freqBase + int(args[0]&63)
				switch program[voice.freqPos] {
				case futureLoop:
					voice.literals = 2
				case futureEnd:
					voice.literals = 1
				}

			case futureSequence:
				voice.freqBase = int(args[0]) * futureBlockSize
				voice.freqPos = voice.freqBase

			case futureHold:
				voice.freqPos++
				if args[0] != 0 {
					voice.freqWait = int(args[0]) - 1
					return
				}
			}

		case futureSetWave, futureSwapWave, futureVibrato, futureSubSample, futureBend:
			if !module.fc14 && command >= futureSubSample {
				voice.pitch = command
				return
			}

			count := 2
			if command == futureSetWave || command == futureSwapWave {
				count = 1
			}

			if len(args) <= count {
				voice.freqPos = len(program)
				return
			}

			switch command {
			case futureSetWave, futureSwapWave:
				voice.wave = args[0]
				voice.swap = command == futureSwapWave
			case futureSubSample:
				voice.wave = futureSubBase + args[0]*futureSubCount + args[1]
			case futureVibrato:
				voice.vibSpeed, voice.vibDepth = int(args[0]), int(args[1])
			case futureBend:
				voice.pitchStep, voice.pitchLeft = int(int8(args[0])), args[1]
			}

			if command == futureSetWave || command == futureSubSample {
				voice.volPos, voice.volWait = voice.volBase+futureVolumeHead, 0
			}

			voice.pitch = args[count]
			voice.freqPos += count + 1
			return

		default:
			voice.pitch = command
			return
		}
	}

	voice.freqPos = len(program)
}

func (voice *futureVoice) volumeBend() {
	voice.volPhase = !voice.volPhase
	if voice.volPhase {
		voice.volLeft--
		target := int(voice.volume) + voice.volStep
		if target < 0 || target >= 128 {
			voice.volLeft = 0
		}

		voice.volume = byte(min(64, max(0, target)))
	}
}

func (voice *futureVoice) volumeTick(module *futureModule) {
	if voice.volLeft != 0 {
		voice.volumeBend()
		return
	}

	if voice.volWait > 0 {
		voice.volWait--
		return
	}

	program := module.volume
	voice.volWait = voice.volSpeed - 1
	for range futureMaxJumps {
		if voice.volPos >= len(program) {
			return
		}

		command := program[voice.volPos]
		voice.volPos++
		args := program[voice.volPos:]
		switch command {
		case futureEnd:
			voice.volPos = len(program)
			return

		case futureLoop:
			if len(args) == 0 {
				return
			}

			offset := (args[0] & 63) - futureVolumeHead
			voice.volPos = voice.volBase + futureVolumeHead + int(offset)

		case futureHold:
			if len(args) == 0 {
				return
			}

			voice.volPos++
			if args[0] != 0 || voice.volSpeed > 1 {
				voice.volWait += int(args[0]) - 1
				return
			}

		default:
			if command == futureBend && module.fc14 {
				if len(args) < 2 {
					voice.volPos = len(program)
					return
				}

				voice.volStep, voice.volLeft = int(int8(args[0])), args[1]
				voice.volPos += 2
				voice.volumeBend()
			} else {
				voice.volume = min(command&127, 64)
			}

			return
		}
	}

	voice.volPos = len(program)
}

func (voice *futureVoice) tick(module *futureModule) (int, period.Amiga) {
	voice.frequencyTick(module)
	voice.volumeTick(module)
	if voice.pitchLeft != 0 {
		voice.pitchPhase = !voice.pitchPhase
		if voice.pitchPhase {
			voice.pitchLeft--
			voice.periodAdd -= voice.pitchStep * 4
		}
	}

	if voice.porta != 0 {
		voice.portaPhase = !voice.portaPhase
		if voice.portaPhase {
			voice.portaAdd -= voice.porta * 4
		}
	}

	key := int(voice.pitch & 127)
	if voice.pitch < 128 {
		key = (key + int(voice.key)) & 127
	}

	var vibrato int
	if voice.vibDelay > 0 {
		voice.vibDelay--
	} else if voice.vibDepth > 0 {
		if voice.vibRising {
			voice.vibValue += voice.vibSpeed
			if voice.vibValue > voice.vibDepth*2 {
				voice.vibValue, voice.vibRising = voice.vibDepth*2, false
			}
		} else {
			voice.vibValue -= voice.vibSpeed
			if voice.vibValue < 0 {
				voice.vibValue, voice.vibRising = 0, true
			}
		}

		vibrato = voice.vibValue - voice.vibDepth
		for oct := key; oct < 48; oct += 12 {
			vibrato *= 2
		}
	}

	semitone := 71
	switch {
	case key < 48:
		semitone = key + 24
	case key >= 60 && key < 120:
		semitone = key - 48
	}

	converter := modPeriod.MODConverter{AmigaConverter: period.AmigaConverter{MinPeriod: futureMinPeriod, MaxPeriod: futureMaxPeriod}}
	base := converter.GetPeriod(note.Normal(semitone))
	value := int(base) + voice.periodAdd + voice.portaAdd + vibrato*4
	return semitone, period.Amiga(min(futureMaxPeriod, max(futureMinPeriod, value)))
}
