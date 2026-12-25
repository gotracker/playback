package load

import "encoding/binary"

type ftmVoice struct {
	level, pitch                 int
	fadeStart, fadeLeft, fadeLen int
	bendStart, bendEnd, bendLeft int
	bendLen                      int
	active                       bool
	work, effect, line, wait     int
	loop                         int
}

func (voice *ftmVoice) start(lane int, cell uint16, speed int, event *ftmTick) {
	code, param, key := int(cell>>12), int(cell>>6)&63, int(cell&63)
	if key > 0 && key < 35 {
		pitch := (key - 1) * ftmPitchUnits
		voice.bendLeft = 0
		if code == 12 && param != 0 {
			voice.bendStart, voice.bendEnd = voice.pitch, pitch
			voice.bendLeft, voice.bendLen = speed*param, speed*param
		} else {
			voice.pitch = pitch
			if code == 12 {
				event.pitch[lane] = uint16(pitch + 1)
			}
		}

		event.levels[lane] = byte(voice.level + 1)
	}

	switch code {
	case 1, 2, 3, 4, 5, 6, 7, 8, 9, 10:
		voice.level, voice.fadeLeft = ((code-1)*64+4)/9, 0
		event.levels[lane] = byte(voice.level + 1)
	case 11:
		voice.active, voice.effect, voice.work = true, param, lane
		voice.line, voice.wait, voice.loop = 0, 0, 0
	case 13:
		voice.fadeStart = voice.level
		voice.fadeLeft, voice.fadeLen = speed*param, speed*param
		if param == 0 {
			voice.level, event.levels[lane] = 0, 1
		}
	}
}

func (voice *ftmVoice) advance(lane int, event *ftmTick) {
	if voice.fadeLeft > 0 {
		voice.fadeLeft--
		voice.level = voice.fadeStart * voice.fadeLeft / voice.fadeLen
		event.levels[lane] = byte(voice.level + 1)
	}

	if voice.bendLeft > 0 {
		voice.bendLeft--
		voice.pitch = voice.bendEnd + (voice.bendStart-voice.bendEnd)*voice.bendLeft/voice.bendLen
		event.pitch[lane] = uint16(voice.pitch + 1)
	}
}

func (voice *ftmVoice) run(voices *[ftmChannels]ftmVoice, effects *[64][]byte, event *ftmTick, budget *int) error {
	if voice.wait > 0 {
		voice.wait--
	}

	const limitPerTick = 4096
	for step := 0; voice.active && voice.wait == 0; step++ {
		program := effects[voice.effect]
		if voice.line >= len(program)/4 {
			voice.active = false
			break
		}

		if step == limitPerTick || *budget == 0 {
			return errInvalidModule
		}

		*budget--
		item := binary.BigEndian.Uint32(program[4*voice.line:])
		voice.line++
		code, high, low := byte(item>>24), int(item>>12)&4095, int(item&4095)
		param, lane := int(byte(item)), voice.work
		target := &voices[lane]
		switch code {
		case 1:
			voice.wait = int(uint16(item))
			voice.active = voice.wait != 0
		case 2:
			voice.line = low
		case 3:
			if voice.loop == 0 {
				voice.loop = high + 1
			}

			voice.loop--
			if voice.loop != 0 {
				voice.line = low
			}
		case 4:
			if high >= len(effects) {
				return errInvalidModule
			}

			voice.effect, voice.line = high, low
		case 5:
			voice.active = false
		case 6, 7, 8, 9, 10, 11:
			value := target.level
			if code <= 8 {
				value = target.pitch / (ftmPitchUnits / 16)
			}

			if [3]bool{value == high, value < high, value > high}[code%3] {
				voice.line = low
			}
		case 18:
			event.cut &^= 1 << lane
			event.play |= 1 << lane
		case 19:
			event.play &^= 1 << lane
			event.cut |= 1 << lane
		case 23, 25, 26:
			pitch := low * (ftmPitchUnits / 8)
			if code == 25 {
				pitch = target.pitch + pitch
			} else if code == 26 {
				pitch = target.pitch - pitch
			}

			target.pitch = max(0, min(271*(ftmPitchUnits/8), pitch))
			event.pitch[lane] = uint16(target.pitch + 1)
		case 27, 28, 29:
			if code == 28 {
				param = target.level + param
			} else if code == 29 {
				param = target.level - param
			}

			target.level = max(0, min(64, param))
			event.levels[lane] = byte(target.level + 1)
		case 40:
			target.pitch = voices[param&7].pitch
			event.pitch[lane] = uint16(target.pitch + 1)
		case 41:
			target.level = voices[param&7].level
			event.levels[lane] = byte(target.level + 1)
		case 56:
			voice.work = param & 7
		case 57:
			voice.work = (lane + param) & 7
		case 58:
			event.global = byte(min(param, 64) + 1)
		case 59:
			timer := max(ftmMinTimer, min(ftmMaxTimer, uint16(item)))
			event.bpm = uint16(ftmClock/float64(timer) + 0.5)
		case 60:
			if param == 0 {
				return errInvalidModule
			}

			event.speed = byte(param)
		}
	}

	return nil
}
