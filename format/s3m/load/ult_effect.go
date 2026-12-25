package load

import (
	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
)

func ultEvent(row layout.Row, lane int, event []byte, version byte) ultCell {
	pitch := s3mfile.Note(0xff)
	if event[0] > 0 && event[0] <= 96 {
		pitch = amfPitch(int(event[0]) + 11)
	}

	if pitch != 0xff || event[1] != 0 {
		setNote(row, lane, pitch, event[1])
	}

	first, left := ultCommand(event[2]&15, event[3], version)
	second, right := ultCommand(event[2]>>4, event[4], version)
	var cell ultCell
	if second == 'O' && first != 'O' {
		first, left, second, right = second, right, first, left
	}

	if first == 'O' {
		offset := int(left) * 4
		if second == 'O' {
			offset = (int(right)<<8 | int(left)) >> 6
			second = 0
		}

		left = byte(offset)
		if offset > 255 {
			cell.offset = offset * 256
		}
	} else if first == second {
		second = 0
	}

	for _, pair := range [2][2]byte{{first, left}, {second, right}} {
		command, param := pair[0], pair[1]
		switch command {
		case 0:
			continue
		case 'v':
			setVolume(row, lane, byte((int(param)+2)/4))
			continue
		case 'p':
			if first != 0 && second != 0 && first != 'v' && second != 'v' {
				setVolume(row, lane, 128+byte((int(param)*64+7)/15))
				continue
			}

			command, param = 'S', 0x80|param
		case 'r':
			cell.reverse = true
			continue
		case 'k':
			setNote(row, lane, 0xfe, 0)
			continue
		case 'A':
			if param == 0 {
				param, cell.reset = 6, true
			}
		}

		if row[lane].HasCommand() {
			cell.other, cell.param = command, param
		} else {
			setCommand(row, lane, command, param)
		}
	}

	cell.Data = row[lane]
	return cell
}

func ultCommand(code, param, version byte) (byte, byte) {
	commands := [...]byte{'J', 'F', 'E', 'G', 'H', 0, 0, 'R', 0, 'O', 'D', 'p', 'v', 'C', 0, 'A'}
	command := commands[code]
	switch code {
	case 0:
		if version < '3' || param == 0 {
			command = 0
		}
	case 5:
		if param&15 == 2 || param>>4 == 2 {
			command = 'r'
		} else if version >= '3' && (param&15 == 12 || param>>4 == 12) {
			command = 'k'
		}
	case 7:
		if version < '4' {
			command = 0
		}
	case 10:
		if param&0xf0 != 0 {
			param &= 0xf0
		}
	case 11:
		param &= 15
	case 14:
		value := param & 15
		switch param >> 4 {
		case 1, 2:
			command, param = 'G'-(param>>4), 0xf0|value
		case 8:
			if version >= '4' {
				command, param = 'S', 0x60|value
			}
		case 9:
			command, param = 'Q', value
		case 10:
			command, param = 'D', value<<4|15
		case 11:
			command, param = 'D', 0xf0|value
		case 12, 13:
			command = 'S'
		}
	case 15:
		if param > 0x2f {
			command = 'T'
		}
	}

	return command, param
}
