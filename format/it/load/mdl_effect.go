package load

import (
	"strings"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/period"
)

type mdlEffect struct {
	command, param byte
}

func (effect mdlEffect) weight() int {
	const ascending = "\x00RHSZPXFEDKvOIQJGLMWVTABC"
	return strings.IndexByte(ascending, effect.command)
}

func (effect mdlEffect) write(cell *channel.Data[period.Hertz]) {
	if effect.command == 0 {
		return
	}

	if effect.command == 'v' {
		cell.What |= itfile.ChannelDataFlagVolPan
		cell.VolPan = min(effect.param, 64)
		return
	}

	cell.What |= itfile.ChannelDataFlagCommand
	cell.Effect = channel.Command(effect.command - '@')
	cell.EffectParameter = channel.DataEffect(effect.param)
}

func (effect mdlEffect) volumeColumn(force bool) (byte, bool) {
	param := effect.param
	switch effect.command {
	case 'v':
		return min(param, 64), true
	case 'E', 'F':
		if param < 40 && (force || param%4 == 0) {
			return 105 + 10*(effect.command-'E') + param/4, true
		}
	case 'G':
		for slot, value := range [...]byte{0, 1, 4, 8, 16, 32, 64, 96, 128, 255} {
			if param == value || force && param <= value || param >= 0xf0 && slot == 9 {
				return 193 + byte(slot), true
			}
		}
	case 'H':
		if param <= 9 || force {
			return 203 + min(param&15, 9), true
		}
	case 'X':
		if param == 255 {
			return 192, true
		}

		return 128 + param/4, true
	case 'D':
		high, low := param>>4, param&15
		switch {
		case param == 0:
			return 0, false
		case low == 0:
			return 85 + high, high <= 9
		case high == 0:
			return 95 + low, low <= 9
		case low == 15:
			return 65 + high, high <= 9
		case high == 15:
			return 75 + low, low <= 9
		}
	case 'S':
		if param>>4 == 8 {
			return 130 + (param&15)*4, true
		}
	}

	return 0, false
}

func writeMDLDBMEffects(cell *channel.Data[period.Hertz], first, second mdlEffect) mdlEffect {
	if first.command == 0 {
		second.write(cell)
		return mdlEffect{}
	}

	if second.command == 0 {
		first.write(cell)
		return mdlEffect{}
	}

	if !cell.What.HasVolPan() {
		for attempt := range 4 {
			if column, ok := first.volumeColumn(attempt >= 2); ok {
				cell.What |= itfile.ChannelDataFlagVolPan
				cell.VolPan = column
				second.write(cell)
				return mdlEffect{}
			}

			first, second = second, first
		}
	}

	if first.weight() > second.weight() {
		first, second = second, first
	}

	second.write(cell)
	return first
}

func convertMDLEffect(number, param byte) mdlEffect {
	const commands = "\x00FEGHJ\x00TXS\x00BVCSADDQRI\x00"
	command := commands[number]
	value := param & 15
	switch number {
	case 8:
		param = (param & 127) * 2
	case 9:
		if param >= 0xc0 {
			return mdlEffect{}
		}

		param = 0x78 + (param>>6)*2
	case 12:
		param = byte((int(param) + 1) / 2)
	case 13:
		param = 10*(param>>4) + value
	case 14:
		switch param >> 4 {
		case 0, 3, 8:
			return mdlEffect{}
		case 1:
			command, param = 'P', min(value, 14)<<4|15
		case 2:
			command, param = 'P', 0xf0|min(value, 14)
		case 4, 5, 6, 7, 9:
			command, param = amsExtendedMOD(param)
		case 10:
			command, param = 'W', (value+1)<<3&0xf0
		case 11:
			command, param = 'W', (value+1)>>1
		case 15:
			command = 'O'
		}
	case 16:
		switch {
		case param < 0xe0:
			param = min(param>>2, 15) << 4
		case param < 0xf0:
			param = value<<2 | 15
		default:
			param = value<<4 | 15
		}
	case 17:
		if param < 0xe0 {
			param = min(param>>2, 15)
		} else if param < 0xf0 {
			param = 0xf0 | value>>2
		}
	}

	return mdlEffect{command, param}
}

func applyMDLEffects(cell *channel.Data[period.Hertz], volume, commands, left, right byte) uint16 {
	secondNumber := commands >> 4
	if secondNumber >= 1 && secondNumber <= 6 {
		secondNumber += 15
	}

	first := convertMDLEffect(commands&15, left)
	second := convertMDLEffect(secondNumber, right)
	if first.command == 'O' || second.command == 'O' {
		offset, other := &first, &second
		var low byte
		if first.command == 'O' {
			low = second.param
			if second.command == 'O' {
				second = mdlEffect{}
			}
		} else {
			offset, other = other, offset
		}

		high := offset.param & 15
		offset.param = low
		if high != 0 {
			if other.weight() < offset.weight() {
				offset.write(cell)
				return uint16(high)<<8 | uint16(low)
			}

			offset.param = 255
		}
	}

	if volume != 0 {
		cell.What |= itfile.ChannelDataFlagVolPan
		cell.VolPan = byte((int(volume) + 2) / 4)
	}

	if second.command == 'D' && first == (mdlEffect{'H', 0}) {
		first = mdlEffect{'K', second.param}
		second = mdlEffect{}
	}

	if first.command == second.command && first.command != 'S' {
		first = mdlEffect{}
	}

	writeMDLDBMEffects(cell, first, second)
	return 0
}
