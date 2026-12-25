package load

import (
	"errors"
	"math"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/period"
)

type symMODChannel struct {
	key                   itfile.Note
	instrument, level     byte
	gain, from            byte
	depth, rate           byte
	phase, retrigger      int
	volumeStep, pitchStep int
	volumeAcc, pitchAcc   int
	vibrato, tremolo      byte
}

func (state *symMODChannel) convert(module *symMODModule, event []byte, bank []symMODSample, transpose int, speed *byte) (channel.Data[period.Hertz], int, error) {
	var cell channel.Data[period.Hertz]
	command, key, param, slot := event[0], event[1], event[2], int(event[3])
	position := -1
	valid := key <= 84 && slot < len(bank) && slot < 255
	pitch := int(key) + 24
	if valid && module.instrument(slot)[142]&1 == 0 {
		pitch = min(max(pitch+transpose, 0), 119)
	}

	trigger := func() {
		if state.instrument != 0 {
			cell.What |= itfile.ChannelDataFlagNote | itfile.ChannelDataFlagInstrument
			cell.Note, cell.Instrument = state.key, state.instrument
		}
	}

	level := func() {
		mdlEffect{'M', byte((int(state.level)*int(state.gain) + 50) / 100)}.write(&cell)
	}

	switch command {
	case 0:
		switch {
		case param <= 200:
			if key <= 84 {
				if !valid {
					return cell, -1, errors.New("SymMOD: invalid note instrument")
				}

				state.key, state.instrument = itfile.Note(pitch), byte(slot+1)
				state.pitchStep = 0
				trigger()
			}

			if param > 0 && (key <= 84 || param < 100) {
				value := byte((int(min(param, 100))*64 + 50) / 100)
				if state.level != value || state.volumeStep != 0 {
					state.level, state.volumeStep = value, 0
					level()
				}
			}
		case param == 254:
			cell.What, cell.Note = itfile.ChannelDataFlagNote, 254
			return cell, -1, nil
		case param == 253 || param == 252:
			trigger()
		case param == 251:
			if state.instrument != 0 && bank[state.instrument-1].cue != 0 {
				trigger()
				position = bank[state.instrument-1].cue
			} else {
				cell.What, cell.Note = itfile.ChannelDataFlagNote, 255
			}
		case param == 250:
			*speed = max(*speed, 2) - 1
		case param == 249:
			*speed = min(*speed, 254) + 1
		case param == 248 && valid && byte(slot+1) == state.instrument:
			state.key, state.pitchStep = itfile.Note(pitch), 0
			cell.What, cell.Note = itfile.ChannelDataFlagNote, state.key
			mdlEffect{'G', 255}.write(&cell)
		case param >= 242 && param <= 247:
			mdlEffect{"EF"[param&1], 0xf0 | (8 >> ((param - 242) / 2))}.write(&cell)
		}
	case 1, 2:
		state.volumeStep, state.volumeAcc = int(param)*(3-2*int(command)), 0
	case 3, 4:
		state.pitchStep, state.pitchAcc = int(param)*(7-2*int(command)), 0
	case 5, 6:
		if key <= 84 && !valid {
			return cell, -1, errors.New("SymMOD: invalid offset instrument")
		}

		if valid {
			if command == 6 || state.instrument == 0 {
				state.key = itfile.Note(pitch)
			}

			state.instrument = byte(slot + 1)
		}

		trigger()
		if state.instrument != 0 {
			fraction := int(param) + int(state.from)
			if state.depth != 0 {
				fraction -= int(math.Round(float64(state.depth) * (1 + math.Cos(float64(state.phase)*math.Pi/512)) / 4))
			}

			frames := len(bank[state.instrument-1].pcm)
			position = int(int64(min(max(fraction, 0), 255)) * int64(frames) / 256)
		}
	case 7:
		state.from, state.depth, state.rate = param, 0, 0
	case 8:
		state.from += param
	case 9:
		*speed = param
		if *speed == 0 {
			*speed = 4
		}
	case 12:
		state.tremolo = min(event[3]>>3, 15)<<4 | min(param>>3, 15)
	case 13:
		state.vibrato = min(event[3]>>3, 15)<<4 | min(param, 15)
	case 14:
		state.depth, state.rate = param, event[3]
	case 15:
		if valid && param != 0 {
			distance := pitch - int(state.key)
			state.key, state.pitchStep = itfile.Note(pitch), 0
			cell.What, cell.Note = itfile.ChannelDataFlagNote, state.key
			mdlEffect{'G', byte(min(255, max(distance, -distance)*16/int(param)))}.write(&cell)
		}
	case 16:
		if param != 0 {
			state.retrigger = int(param) * (slot + 1)
			mdlEffect{'Q', byte(min(15, slot+1))}.write(&cell)
		}
	case 18:
		state.key = itfile.Note(min(max(int(state.key)+int(int8(param)), 0), 119))
		cell.What, cell.Note = itfile.ChannelDataFlagNote, state.key
		mdlEffect{'G', 255}.write(&cell)
	case 19:
		if key == 0 || key == 4 {
			state.gain = min(param, 100)
			if key == 4 {
				state.gain = byte(int(state.gain) * min(128, 256-slot) / 128)
			}

			level()
		}
	}

	state.phase = (state.phase + int(state.rate)*int(*speed)) % 1024
	state.volumeAcc += state.volumeStep * int(*speed)
	state.pitchAcc += state.pitchStep * int(*speed)
	if state.retrigger != 0 {
		state.retrigger = max(0, state.retrigger-int(*speed))
		if !cell.HasCommand() {
			mdlEffect{'Q', 0}.write(&cell)
		}
	}

	if !cell.HasCommand() {
		switch {
		case state.volumeStep != 0 && (state.volumeAcc >= 30 || state.volumeAcc <= -30):
			symMODSlide(&state.volumeAcc, int(*speed), true).write(&cell)
		case state.pitchStep != 0 && (state.pitchAcc >= 30 || state.pitchAcc <= -30):
			symMODSlide(&state.pitchAcc, int(*speed), false).write(&cell)
		case state.vibrato != 0:
			mdlEffect{'H', state.vibrato}.write(&cell)
		case state.tremolo != 0:
			mdlEffect{'R', state.tremolo}.write(&cell)
		}
	}

	return cell, position, nil
}

func symMODSlide(accumulator *int, speed int, volume bool) mdlEffect {
	const scale = 30
	amount := max(*accumulator, -*accumulator)
	up := *accumulator > 0
	ticks := speed - 1
	fine := ticks == 0 || amount < scale*ticks
	limit := 223
	if volume || fine {
		limit = 15
	}

	if fine {
		ticks = 1
	}

	step := min(limit, (amount+ticks*scale/2)/(ticks*scale))
	if up {
		*accumulator -= step * ticks * scale
	} else {
		*accumulator += step * ticks * scale
	}

	param := byte(step)
	if volume {
		if fine {
			param |= 0xf0
		}

		if up {
			param = param<<4 | param>>4
		}

		return mdlEffect{'N', param}
	}

	if fine {
		param |= 0xf0
	}

	if up {
		return mdlEffect{'F', param}
	}

	return mdlEffect{'E', param}
}
