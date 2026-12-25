package load

import (
	"bytes"
	"encoding/binary"
	"io"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/song"
)

func (mode gdmSystem) patterns(input []byte, count, channels int) ([]song.Pattern, bool, error) {
	amiga := mode.origin == gdmMOD && channels == 4
	patterns := make([]song.Pattern, count)
	for number := range patterns {
		if len(input) < 2 {
			return nil, false, io.ErrUnexpectedEOF
		}

		size := int(binary.LittleEndian.Uint16(input))
		if size < 2 || size > len(input) {
			return nil, false, errInvalidModule
		}

		chunk := bytes.NewBuffer(input[2:size])
		input = input[size:]
		pattern := importedPattern(64, channels)
		patterns[number] = pattern
		for rowNum := 0; rowNum < len(pattern) && chunk.Len() != 0; {
			flags, _ := chunk.ReadByte()
			if flags == 0 {
				rowNum++
				continue
			}

			lane := int(flags & 31)
			if lane >= channels {
				return nil, false, errInvalidModule
			}

			row := pattern[rowNum].(layout.Row)
			if flags&0x20 != 0 {
				pair := chunk.Next(2)
				if len(pair) != 2 {
					return nil, false, io.ErrUnexpectedEOF
				}

				pitch := s3mfile.Note(0xff)
				if value := pair[0] & 0x7f; value != 0 {
					value--
					pitch = amfPitch(int(value>>4)*12 + int(value&15))
					amiga = amiga && pitch >= 0x30 && pitch < 0x60
				}

				setNote(row, lane, pitch, pair[1])
			}

			if flags&0x40 != 0 {
				row[lane].What &^= 0xc0
				for {
					pair := chunk.Next(2)
					if len(pair) != 2 {
						return nil, false, io.ErrUnexpectedEOF
					}

					mode.effect(row, lane, pair[0]&31, pair[1])
					if pair[0]&0x20 == 0 {
						break
					}
				}
			}
		}
	}

	return patterns, amiga, nil
}

func (mode gdmSystem) effect(row layout.Row, lane int, code, param byte) {
	mod := mode.modColumns()
	if !mod {
		switch {
		case code == 12:
			setVolume(row, lane, min(param, 64))
			return
		case code == 30 && param>>4 == 8 && !row[lane].What.HasVolume():
			setVolume(row, lane, 128+byte((int(param&15)*64+8)/15))
			return
		}
	}

	cell := &row[lane]
	cell.What &^= 0x80
	cell.Command, cell.Info, cell.MODEffect = 0, 0, 0
	if mod {
		cell.What &^= 0x40
	}

	switch code {
	case 1, 2:
		if mode.origin != gdmMOD {
			param = min(param, 0xdf)
		}
	case 5, 6:
		if param >= 16 {
			param &= 0xf0
		}
	case 8, 15, 16, 18, 19, 20, 31:
		if code == 18 && mod {
			setCommand(row, lane, '@'+channel.MODRetriggerCommand, param&15)
			return
		}

		commands := [32]byte{8: 'I', 15: 'A', 16: 'J', 18: 'Q', 19: 'V', 20: 'U', 31: 'T'}
		setCommand(row, lane, commands[code], param)
		return
	case 13:
		param = (param/10)<<4 | param%10
	case 14:
		if param>>4 == 8 || param>>4 == 9 {
			setCommand(row, lane, 'F'-(param>>4-8), 0xe0|param&15)
			return
		}
	case 30:
		if param == 1 {
			setCommand(row, lane, 'S', 0x91)
		} else if param>>4 == 8 {
			setCommand(row, lane, 'S', param)
		}

		return
	case 3, 4, 7, 9, 10, 11, 12:
	default:
		return
	}

	if mod {
		asylumEffect(row, lane, code, param)
	} else {
		dsmEffect(row, lane, code, param)
	}
}
