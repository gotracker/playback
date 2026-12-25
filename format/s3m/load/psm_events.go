package load

import (
	"io"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/song"
)

type psmFormat byte

const (
	psmOld psmFormat = iota
	psmNew
	psmSinaria
)

func (format psmFormat) events(pattern song.Pattern, input []byte) error {
	for len(input) != 0 && len(pattern) != 0 {
		flags := input[0]
		input = input[1:]
		if format == psmOld && flags == 0 {
			pattern = pattern[1:]
			continue
		}

		number := int(flags & 31)
		if format == psmOld {
			flags = flags&0x80 | (flags&0xe0)>>1
		} else {
			if len(input) == 0 {
				return io.ErrUnexpectedEOF
			}

			number, input = int(input[0]), input[1:]
		}

		row := pattern[0].(layout.Row)
		if number >= len(row) || flags&0xf0 == 0 {
			return errInvalidModule
		}

		if flags&0xc0 != 0 {
			pitch := s3mfile.Note(s3mfile.EmptyNote)
			if row[number].HasNote() {
				pitch = row[number].Note
			}

			if flags&0x80 != 0 {
				if len(input) == 0 {
					return io.ErrUnexpectedEOF
				}

				note := input[0]
				input = input[1:]
				switch {
				case note >= 0xfe:
					pitch = 0xfe
				case format == psmNew && note <= 0x80:
					pitch = dsmPitch((note>>4)*12 + note&15)
				case format != psmNew && note < 85:
					pitch = dsmPitch(note + 23)
				default:
					return errInvalidModule
				}
			}

			instrument := row[number].Instrument
			if flags&0x40 != 0 {
				if len(input) == 0 {
					return io.ErrUnexpectedEOF
				}

				instrument, input = input[0], input[1:]
				if format != psmOld {
					if instrument == 255 {
						return errInvalidModule
					}

					instrument++
				}
			}

			setNote(row, number, pitch, instrument)
		}

		if flags&0x20 != 0 {
			if len(input) == 0 {
				return io.ErrUnexpectedEOF
			}

			level := input[0]
			input = input[1:]
			if format != psmOld {
				level = (min(level, 127) + 1) / 2
			}

			setVolume(row, number, min(level, 64))
		}

		if flags&0x10 != 0 {
			if len(input) < 2 {
				return io.ErrUnexpectedEOF
			}

			effect, param := input[0], input[1]
			input = input[2:]
			if format == psmOld {
				effect, param = psm16Effect(effect, param)
			}

			switch {
			case effect == 0x29:
				if len(input) < 2 {
					return io.ErrUnexpectedEOF
				}

				param, input = input[0], input[2:]
			case effect == 0x33 && format != psmOld:
				if len(input) == 0 {
					return io.ErrUnexpectedEOF
				}

				param, input = param/2, input[1:]
			}

			format.effect(row, number, effect, param)
		}
	}

	return nil
}

func psm16Effect(effect, param byte) (byte, byte) {
	switch effect {
	case 1, 2, 3, 4:
		return effect, param
	case 0x0f:
		return 0x11, param & 15
	case 0x10:
		return 0x10, param << 4
	case 0x11:
		return 0x12, param << 4
	case 0x16:
		return 0x17, param << 4
	case 0x17, 0x29:
		return effect + 1, param & 15
	case 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x14, 0x15, 0x1e, 0x1f, 0x28, 0x2a, 0x2b, 0x32, 0x33, 0x34, 0x35, 0x3c, 0x3d, 0x46, 0x47, 0x48:
		return effect + 1, param
	default:
		return 0, 0
	}
}

func (format psmFormat) effect(row layout.Row, number int, effect, param byte) {
	command := byte('S')
	switch effect {
	case 1, 2, 3, 4:
		command = 'D'
		if format == psmNew {
			if effect == 4 && param < 2 {
				setCommand(row, number, command, param|0xf0)
				return
			}

			param >>= 1
		}

		param &= 15
		if effect <= 2 {
			param <<= 4
		}

		if effect == 1 {
			param |= 15
		} else if effect == 3 {
			param |= 0xf0
		}
	case 0x0b, 0x0c, 0x0d, 0x0e:
		command = 'F'
		if effect >= 0x0d {
			command = 'E'
		}

		if format == psmNew {
			if param < 4 {
				param |= 0xf0
			} else {
				param >>= 2
			}
		}

		if effect&1 != 0 {
			param |= 0xf0
		}
	case 0x0f:
		command = 'G'
		if format == psmNew {
			param >>= 2
		}
	case 0x10:
		command, param = 'L', param&0xf0
	case 0x11:
		if format != psmOld {
			param &= 1
		}

		param |= 0x10
	case 0x12:
		command, param = 'L', param>>4
	case 0x13:
		command = 'S'
	case 0x15:
		command = 'H'
	case 0x16:
		param = 0x30 | param&15
	case 0x17, 0x18:
		command = 'K'
		if effect == 0x17 && format != psmOld {
			param |= 0xf0
		}
	case 0x1f:
		command = 'R'
	case 0x20:
		param = 0x40 | param&15
	case 0x29:
		command = 'O'
	case 0x2a:
		command = 'Q'
	case 0x2b:
		param = 0xc0 | param&15
	case 0x2c:
		param = 0xd0 | param&15
	case 0x33:
		command = 'B'
	case 0x34:
		command = 'C'
		if format == psmOld && param < 64 {
			param = param/10<<4 | param%10
		} else {
			param = 0
		}
	case 0x35:
		param = 0xb0 | param&15
	case 0x36:
		param = 0xe0 | param&15
	case 0x3d:
		command = 'A'
	case 0x3e:
		command = 'T'
	case 0x47:
		command = 'J'
	case 0x48:
		param = 0x20 | param&15
	case 0x49:
		param = 0x80 | param&15
	default:
		return
	}

	setCommand(row, number, command, param)
}
