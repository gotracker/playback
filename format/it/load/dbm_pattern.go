package load

import (
	"encoding/binary"
	"errors"
	"io"
	"strings"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/song"
)

func readDBMPatterns(data []byte, count, channels int) ([]song.Pattern, error) {
	patterns := make([]song.Pattern, count)
	for number := range patterns {
		if len(data) < 6 {
			return nil, io.ErrUnexpectedEOF
		}

		rows, size := int(binary.BigEndian.Uint16(data)), binary.BigEndian.Uint32(data[2:])
		data = data[6:]
		if rows == 0 || rows > 256 || size > uint32(len(data)) {
			return nil, errors.New("DBM: invalid pattern header")
		}

		src := amsReader{data: data[:size:size]}
		data = data[size:]
		pattern := make(song.Pattern, rows)
		for index := range pattern {
			row := make(layout.Row[period.Hertz], channels)
			pattern[index] = row
			var lost []mdlEffect
			for len(src.data) != 0 {
				lane := int(src.u8())
				if lane == 0 {
					break
				}

				if lane > channels {
					return nil, errors.New("DBM: invalid pattern channel")
				}

				cell := &row[lane-1]
				flags := src.u8()
				var fields [6]byte
				for field := range fields {
					if flags&(1<<field) != 0 {
						fields[field] = src.u8()
					}
				}

				if src.err != nil {
					return nil, src.err
				}

				if key := fields[0]; key == 0x1f {
					cell.What |= itfile.ChannelDataFlagNote
					cell.Note = 255
				} else if key > 0 && key < 0xfe {
					pitch := (key>>4)*12 + (key & 15) + 12
					if pitch > 119 {
						return nil, errors.New("DBM: note outside keyboard")
					}

					cell.What |= itfile.ChannelDataFlagNote
					cell.Note = itfile.Note(pitch)
				}

				if fields[1] != 0 {
					cell.What |= itfile.ChannelDataFlagInstrument
					cell.Instrument = fields[1]
				}

				if flags&0x3c != 0 {
					first := convertDBMEffect(fields[4], fields[5])
					second := convertDBMEffect(fields[2], fields[3])
					unused := applyDBMEffects(cell, first, second)
					if strings.IndexByte("ABCTVW", unused.command) >= 0 && len(lost) < channels {
						lost = append(lost, unused)
					}
				}
			}

			for pending := len(lost) - 1; pending >= 0; pending-- {
				for lane := range row {
					if !row[lane].What.HasCommand() {
						lost[pending].write(&row[lane])
						break
					}
				}
			}
		}

		if len(src.data) != 0 {
			return nil, errors.New("DBM: excess pattern data")
		}

		patterns[number] = pattern
	}

	return patterns, nil
}

func applyDBMEffects(cell *channel.Data[period.Hertz], first, second mdlEffect) mdlEffect {
	if second.command == 'v' || second.command == 0 && first.command != 'v' {
		first, second = second, first
	} else if first.command == 'G' && second == (mdlEffect{'O', 0}) {
		second = mdlEffect{}
	} else if second.command == 'G' && first == (mdlEffect{'O', 0}) {
		first = mdlEffect{}
	}

	if first.command == second.command && strings.IndexByte("JXOBvCATMVZ", first.command) >= 0 {
		second = mdlEffect{}
	}

	return writeMDLDBMEffects(cell, first, second)
}

func convertDBMEffect(number, param byte) mdlEffect {
	var command byte
	switch number {
	case 0:
		if param != 0 {
			command = 'J'
		}
	case 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12:
		command = "JFEGHLKRXODBv"[number]
		if (number == 5 || number == 6 || number == 10) && param>>4 != 0 && param>>4 != 15 && param&15 != 15 {
			param &= 0xf0
		}
	case 13:
		command, param = 'C', (param>>4)*10+(param&15)
	case 14:
		switch param >> 4 {
		case 3:
			command, param = 'S', 0x9f
		case 4:
			command, param = 'S', 0xc0
		case 5:
			if param <= 0x51 {
				command, param = 'M', (param&1)*64
			}
		case 7:
			command, param = 'S', 0xa0|(param&15)
		default:
			command, param = amsExtendedMOD(param)
		}
	case 15:
		command = 'T'
		if param < 32 {
			command = 'A'
		}
	case 16:
		command, param = 'V', min(param, 64)*2
	case 17:
		command = 'W'
	case 25:
		command = 'P'
	case 32, 33, 34, 35:
		command, param = 'Z', 128+(number-32)*32+param/8
	}

	return mdlEffect{command, param}
}
