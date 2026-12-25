package format

const (
	mo3Note = 1 << iota
	mo3Instrument
	mo3Volume
	mo3Effect
)

type mo3Cell struct {
	mask, note, instrument, volume, effect, param byte
}

func (music *mo3Music) pattern(number int) ([]mo3Cell, error) {
	rows := music.rows(number)
	cells := make([]mo3Cell, rows*music.channels)
	for channel := range music.channels {
		position := (number*music.channels + channel) * 2
		index := int(mo3LE.Uint16(music.assignments[position:]))
		if index == 0xffff {
			continue
		}

		if index >= len(music.tracks) {
			return nil, errMO3
		}

		track := music.tracks[index]
		for row := 0; row < rows && len(track) != 0 && track[0] != 0; {
			repeat, commands := int(track[0]>>4), int(track[0]&15)
			track = track[1:]
			if repeat == 0 || len(track) < 2*commands {
				return nil, errMO3
			}

			var cell mo3Cell
			for range commands {
				cell.command(music.dialect, track[0], track[1])
				track = track[2:]
			}

			for range min(repeat, rows-row) {
				cells[row*music.channels+channel] = cell
				row++
			}
		}
	}

	return cells, nil
}

func (cell *mo3Cell) setVolume(value byte) {
	cell.mask |= mo3Volume
	cell.volume = value
}

func (cell *mo3Cell) command(dialect int, command, value byte) {
	switch command {
	case 1:
		cell.mask |= mo3Note
		cell.note = value
		return
	case 2:
		cell.mask |= mo3Instrument
		cell.instrument = value + 1
		return
	case 0x0f:
		if dialect != mo3MOD && dialect != mo3MTM && value <= 64 && cell.mask&mo3Volume == 0 {
			if dialect == mo3XM {
				value += 0x10
			}

			cell.setVolume(value)
			return
		}
	}

	if dialect == mo3S3M || dialect == mo3IT {
		cell.trackerCommand(dialect == mo3IT, command, value)
		return
	}

	var effect byte
	switch command {
	case 6, 0x0b:
		if dialect == mo3XM && cell.mask&mo3Volume == 0 && value&15 == 0 {
			base := byte(0xf0)
			if command == 0x0b {
				base = 0xc0
			}

			cell.setVolume(base | value>>4)
			return
		}

		effect = command - 3
	case 0x14, 0x15, 0x1b:
		base := byte(0x60)
		if command == 0x15 {
			base = 0x80
		} else if command == 0x1b {
			base = 0xd0
		}

		if value >= 16 {
			base += 16
			value >>= 4
		}

		cell.setVolume(base | value)
		return
	case 0x1f, 0x20:
		cell.setVolume(0xa0 + (command-0x1f)*16 + (value & 15))
		return
	case 0x1d, 0x1e:
		effect = 33
		value |= (command - 0x1c) << 4
	case 0x13, 0x16, 0x17, 0x18, 0x19, 0x1a, 0x1c, 0x2e, 0x2f, 0x33:
		effect = [...]byte{0x13: 29, 0x16: 16, 0x17: 17, 0x18: 20, 0x19: 21, 0x1a: 25, 0x1c: 27, 0x2e: 34, 0x2f: 35, 0x33: 32}[command]
	default:
		if command < 3 || command > 0x12 {
			return
		}

		effect = command - 3
	}

	cell.mask |= mo3Effect
	cell.effect, cell.param = effect, value
}

func (cell *mo3Cell) trackerCommand(it bool, command, value byte) {
	if it && cell.mask&mo3Volume == 0 {
		switch command {
		case 6:
			for index, rate := range [...]byte{0, 1, 4, 8, 16, 32, 64, 96, 128, 255} {
				if value == rate {
					cell.setVolume(193 + byte(index))
					return
				}
			}
		case 7:
			if value < 10 {
				cell.setVolume(203 + value)
				return
			}
		case 0x0b:
			if value == 255 || value&3 == 0 {
				cell.setVolume(128 + byte((int(value)+2)/4))
				return
			}
		case 0x30:
			if value < 40 {
				cell.setVolume(65 + value)
			}
			return
		case 0x31, 0x32:
			cell.setVolume(105 + (command-0x31)*10 + min(value, 9))
			return
		case 0x34:
			cell.setVolume(value)
			return
		}
	}

	letters := [...]byte{
		3: 'J', 4: 'F', 5: 'E', 6: 'G', 7: 'H', 8: 'L', 9: 'K', 10: 'R', 11: 'X', 12: 'O', 13: 'D', 14: 'B',
		0x10: 'C', 0x12: 'T', 0x16: 'V',
		0x21: 'A', 'D', 'E', 'F', 'I', 'Q', 'U', 'M', 'N', 'P', 'S', 'T', 'W', 'Y', 'Z',
		0x35: '[', '\\', ']', '^', '_',
	}
	if int(command) >= len(letters) || letters[command] == 0 {
		return
	}

	effect := letters[command] - '@'
	switch command {
	case 0x0b:
		if !it {
			value = byte((int(value) + 1) / 2)
		}
	case 0x12:
		if value < 32 {
			effect = 'A' - '@'
		}
	case 0x22:
		switch cell.effect {
		case 'G' - '@':
			effect = 'L' - '@'
		case 'H' - '@':
			effect = 'K' - '@'
		}
	}

	cell.mask |= mo3Effect
	cell.effect, cell.param = effect, value
}
