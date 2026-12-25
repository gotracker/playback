package load

import (
	"encoding/binary"
	"errors"
	"io"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/song"
)

const (
	galaxyChannelMask = 0x1f
	galaxyVolumeFlag  = 0x20
	galaxyNoteFlag    = 0x40
	galaxyEffectFlag  = 0x80
	galaxyKeyOff      = 0x80
	itGalaxyRelease   = 255
	itGalaxyFade      = 253
)

func galaxyPattern(chunk []byte, channels int, isAM bool) (song.Pattern, error) {
	const headerSize = 5
	if len(chunk) <= headerSize || binary.LittleEndian.Uint32(chunk[1:]) != uint32(len(chunk)-headerSize) {
		return nil, errors.New("Galaxy: invalid pattern size")
	}

	pattern := make(song.Pattern, int(chunk[headerSize])+1)
	data := chunk[headerSize+1:]
	for rowIndex := range pattern {
		row := make(layout.Row[period.Hertz], channels)
		pattern[rowIndex] = row
		for {
			if len(data) == 0 {
				return nil, io.ErrUnexpectedEOF
			}

			flags := data[0]
			data = data[1:]
			if flags == 0 {
				break
			}

			if flags&^galaxyChannelMask == 0 {
				continue
			}

			lane := int(flags & galaxyChannelMask)
			if lane >= channels {
				return nil, errors.New("Galaxy: pattern channel out of range")
			}

			cell := &row[lane]
			if flags&galaxyEffectFlag != 0 {
				if len(data) < 2 {
					return nil, io.ErrUnexpectedEOF
				}

				galaxyEffect(cell, data[1], data[0])
				data = data[2:]
			}

			if flags&galaxyNoteFlag != 0 {
				if len(data) < 2 {
					return nil, io.ErrUnexpectedEOF
				}

				inst, key := data[0], data[1]
				data = data[2:]
				if inst != 0 {
					cell.What |= itfile.ChannelDataFlagInstrument
					cell.Instrument = inst
				}

				if key != 0 {
					cell.What |= itfile.ChannelDataFlagNote
					switch {
					case key == galaxyKeyOff:
						cell.Note = itGalaxyRelease
					case key > galaxyKeyOff:
						cell.Note = itGalaxyFade
					default:
						cell.Note = itfile.Note(key - 1)
					}
				}
			}

			if flags&galaxyVolumeFlag != 0 {
				if len(data) == 0 {
					return nil, io.ErrUnexpectedEOF
				}

				volume := int(data[0])
				data = data[1:]
				if isAM {
					volume = volume * 64 / 127
				}

				cell.What |= itfile.ChannelDataFlagVolPan
				cell.VolPan = byte(min(volume, 64))
			}
		}
	}

	if len(data) != 0 {
		return nil, errors.New("Galaxy: excess pattern data")
	}

	return pattern, nil
}

func galaxyEffect(cell *channel.Data[period.Hertz], command, param byte) {
	const effects = "JFEGHLKRXODB C TVW  MNPQI "
	if int(command) >= len(effects) {
		return
	}

	effect := effects[command]
	switch command {
	case 0:
		if param == 0 {
			return
		}

	case 5, 6, 10, 17, 22:
		if param&0xf0 != 0 {
			param &= 0xf0
		}

	case 8:
		if param <= 0x80 {
			param = byte(min(int(param)*2, 255))
		} else if param == 0xa4 {
			effect, param = 'S', 0x91
		}

	case 12:
		cell.What |= itfile.ChannelDataFlagVolPan
		cell.VolPan = min(param, 64)
		return

	case 13:
		param = (param>>4)*10 + (param & 15)

	case 14:
		effect, param = galaxyExtendedEffect(param)

	case 15:
		if param <= 0x1f {
			effect = 'A'
		}

	case 18:
		cell.What |= itfile.ChannelDataFlagNote
		cell.Note = itGalaxyRelease
		if param == 0 {
			return
		}

		effect, param = 'S', 0xd0|min(param, 15)

	case 25:
		switch param >> 4 {
		case 1:
			effect = 'F'
		case 2:
			effect = 'E'
		}

		param = 0xe0 | (param & 15)
	}

	if effect != ' ' {
		cell.What |= itfile.ChannelDataFlagCommand
		cell.Effect = channel.Command(effect - '@')
		cell.EffectParameter = channel.DataEffect(param)
	}
}

func galaxyExtendedEffect(param byte) (byte, byte) {
	value := param & 15
	switch param >> 4 {
	case 1:
		return 'F', 0xf0 | value
	case 2:
		return 'E', 0xf0 | value
	case 3:
		return 'S', 0x10 | value
	case 4:
		return 'S', 0x30 | value
	case 5:
		return 'S', 0x20 | (value ^ 8)
	case 6:
		return 'S', 0xb0 | value
	case 7:
		return 'S', 0x40 | value
	case 9:
		return 'Q', value
	case 10:
		return 'D', value<<4 | 15
	case 11:
		return 'D', 0xf0 | value
	case 8, 12, 13, 14:
		return 'S', param
	default:
		return ' ', 0
	}
}
