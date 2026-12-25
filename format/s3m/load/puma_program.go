package load

import "math"

type pumaProgram struct {
	code      []byte
	pos       int
	remaining int
	value     int
	transpose bool
}

func (program *pumaProgram) tick(voice *pumaVoice, volume bool) {
	if program.remaining != 0 {
		event := program.code[program.pos-4:]
		if event[0] == 0xa0 {
			start, end := int(int8(event[1])), int(int8(event[2]))
			if volume {
				start, end = min(64, int(event[1])), min(64, int(event[2]))
			}

			program.value = end + int(math.Round(float64((start-end)*program.remaining)/float64(event[3])))
		}

		program.remaining--
		return
	}

	var jumped bool
	for program.pos < len(program.code) {
		event := program.code[program.pos:]
		program.pos += 4
		switch event[0] {
		case 0xc0:
			voice.wave, voice.step = int(event[1]), 0
			if voice.wave >= pumaPCMSlots {
				voice.step = int(int8(event[2]))
				voice.low, voice.high = voice.wave, voice.wave+int(event[3])
			}
		case 0xb0:
			if jumped {
				return
			}

			program.pos = int(event[1])
			jumped = true
		case 0xa0, 0xd0:
			program.transpose = event[0] == 0xd0
			program.value = int(int8(event[1]))
			program.remaining = max(0, int(event[3])-1)
			if volume {
				program.value = min(64, int(event[1]))
				program.remaining = int(event[3])
			}

			return
		case 0xe0:
			if volume {
				voice.active = false
			}

			return
		}
	}
}
