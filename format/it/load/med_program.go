package load

import "math"

const (
	medLevelTable = 0
	medWaveTable  = 1
)

type medProgram struct {
	*medSynth
	pc, speed, delay, slide [2]int
	wave, level, age        int
	arp                     []byte
	arpPos, semitones       int
	periodShift             int
	depth, rate, phase      int
	vibrato, envelope       []byte
	envPos                  int
	envLoop                 bool
}

func (program *medProgram) start(synth *medSynth) {
	*program = medProgram{medSynth: synth, level: 64}
	if synth != nil {
		for table, speed := range synth.speeds {
			program.speed[table] = int(speed)
		}

		program.tick()
	}
}

func (program *medProgram) tick() {
	if program.hold > 0 && program.age == program.hold {
		program.pc[medLevelTable] = program.decay
		program.delay[medLevelTable] = 0
	}

	program.age++
	for table := range program.tables {
		if program.delay[table] > 0 {
			program.delay[table]--
			continue
		}

		if program.speed[table] == 0 && program.age > 1 {
			continue
		}

		program.delay[table] = max(0, program.speed[table]-1)
		if table == medLevelTable {
			program.level = min(64, max(0, program.level+program.slide[table]))
			if len(program.envelope) != 0 {
				sample := int(int8(program.envelope[program.envPos]))
				program.level = (sample + 128) / 4
				if program.envPos+1 < len(program.envelope) {
					program.envPos++
				} else if program.envLoop {
					program.envPos = 0
				}
			}
		} else {
			program.periodShift = min(32767, max(-32768, program.periodShift-program.slide[table]*4))
		}

		program.step(table)
	}

	if len(program.arp) > 0 {
		program.semitones = int(program.arp[program.arpPos])
		program.arpPos = (program.arpPos + 1) % len(program.arp)
	}

	if program.age > 1 {
		program.phase = (program.phase + program.rate) % 512
	}
}

func (program *medProgram) step(table int) {
	script := program.tables[table]
	level := table == medLevelTable
	for range medTableSize {
		position := program.pc[table]
		if position >= len(script) {
			return
		}

		command := script[position]
		position++
		program.pc[table] = position
		switch {
		case command < 0xf0:
			if level && command <= 64 {
				program.level = int(command)
			} else if !level && int(command) < len(program.waves) {
				program.wave = int(command)
			}

			return
		case command == 0xff || command == 0xfb:
			program.pc[table] = len(script)
			return
		case command == 0xfc:
			end := position
			for end < len(script) && script[end] < 128 {
				end++
			}

			program.arp = script[position:end]
			program.arpPos = 0
			program.pc[table] = end + 1
			return
		case command == 0xf6:
			if !level {
				program.periodShift, program.semitones = 0, 0
				program.arp = nil
				return
			}

			continue
		case command == 0xfd || command == 0xf8 || command == 0xf9 || level && command == 0xf7:
			continue
		case position >= len(script):
			return
		}

		value := int(script[position])
		program.pc[table]++
		switch command {
		case 0xf0:
			program.speed[table] = value
		case 0xf1:
			program.delay[table] += max(0, value-1) * program.speed[table]
			return
		case 0xf2:
			program.slide[table] = -value
		case 0xf3:
			program.slide[table] = value
		case 0xf4, 0xf5:
			if level {
				if slot := value & 63; slot < len(program.waves) {
					wave := program.waves[slot]
					program.envelope = wave[:min(len(wave), 128)]
					program.envPos, program.envLoop = 0, command == 0xf5
				}
			} else if command == 0xf4 {
				program.depth = value
			} else {
				program.rate = value
			}

		case 0xf7:
			if value < len(program.waves) {
				program.vibrato = program.waves[value]
			}

		case 0xfa:
			program.pc[1-table], program.delay[1-table] = value, 0
		case 0xfe:
			program.pc[table] = value
		}
	}

	program.pc[table] = len(script)
}

func (program *medProgram) ratio(hz float64) float64 {
	ratio := math.Exp2(float64(program.semitones) / 12)
	shift := float64(program.periodShift)
	if program.depth != 0 {
		phase := program.phase / 16
		value := math.Sin(float64(phase)*math.Pi/16) * 64
		if len(program.vibrato) != 0 {
			value = float64(int8(program.vibrato[phase%len(program.vibrato)]))
		}

		shift += value * float64(program.depth) / 64
	}

	if shift != 0 && hz > 0 {
		const periodClock = 8363 * 1712
		period := periodClock / (hz * ratio)
		ratio *= period / max(220, period+shift)
	}

	return min(ratio, 128)
}
