package load

import (
	"errors"
	"fmt"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/song"
)

const (
	amsEmptyRow     = 0xff
	amsLastPacket   = 0x80
	amsCommandsOnly = 0x40
	amsChannelMask  = 0x1f
	amsMore         = 0x80
	amsVolume       = 0x40
	amsCommandMask  = 0x3f
	amsRelease      = 255
)

func readAMSPattern(data []byte, channels int, velvet bool) (song.Pattern, error) {
	src := amsReader{data: data}
	rows := 64
	if velvet {
		rows = int(src.u8()) + 1
		src.u8()
		src.name()
		if src.err != nil {
			return nil, src.err
		}
	}

	pattern := make(song.Pattern, rows)
	for index := range pattern {
		row := make(layout.Row[period.Hertz], channels)
		pattern[index] = row
		if len(src.data) == 0 {
			continue
		}

		for {
			flags := src.u8()
			if flags == amsEmptyRow {
				break
			}

			lane := int(flags & amsChannelMask)
			if lane >= channels {
				return nil, fmt.Errorf("AMS: invalid channel %d", lane)
			}

			cell := &row[lane]
			more := true
			if flags&amsCommandsOnly == 0 {
				key, instrument := src.u8(), src.u8()
				more = key&amsMore != 0
				key &^= amsMore
				switch {
				case key == 1:
					cell.Note = amsRelease
					cell.What |= itfile.ChannelDataFlagNote
				case velvet && key >= 2 && key <= 121:
					cell.Note = itfile.Note(key - 2)
					cell.What |= itfile.ChannelDataFlagNote
				case !velvet && key >= 12 && key <= 108:
					cell.Note = itfile.Note(min(key+12, 119))
					cell.What |= itfile.ChannelDataFlagNote
				}

				if instrument != 0 {
					cell.Instrument = instrument
					cell.What |= itfile.ChannelDataFlagInstrument
				}
			}

			for more {
				command := src.u8()
				more = command&amsMore != 0
				number := command & amsCommandMask
				if command&amsVolume != 0 {
					cell.VolPan = number
					cell.What |= itfile.ChannelDataFlagVolPan
				} else {
					applyAMSCommand(cell, number, src.u8())
				}
			}

			if src.err != nil {
				return nil, src.err
			}

			if flags&amsLastPacket != 0 {
				break
			}
		}
	}

	if len(src.data) != 0 {
		return nil, errors.New("AMS: excess pattern data")
	}

	return pattern, nil
}

func amsVolume64(value byte) byte {
	return byte(min((int(value)+1)/2, 64))
}

func applyAMSCommand(cell *channel.Data[period.Hertz], number, param byte) {
	var command byte
	switch number {
	case 0x0c:
		cell.What |= itfile.ChannelDataFlagVolPan
		cell.VolPan = amsVolume64(param)
		return
	case 0x00:
		if param == 0 {
			return
		}

		command = 'J'
	case 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x09, 0x0a, 0x0b:
		command = "JFEGHLKRXODB"[number]
	case 0x08:
		command, param = 'X', (param&15)*17
	case 0x0d:
		command, param = 'C', (param>>4)*10+(param&15)
	case 0x0e:
		command, param = amsExtendedMOD(param)
	case 0x0f:
		command = 'A'
		if param >= 32 {
			command = 'T'
		}
	case 0x10:
		if param <= 1 {
			command, param = 'S', 0x9e|param
		}
	case 0x11, 0x12:
		command, param = "FE"[number-0x11], 0xe0|min(param, 15)
	case 0x13:
		command = 'Q'
	case 0x15, 0x16:
		command, param = "LK"[number-0x15], 0xf0|min(amsVolume64(param), 8)
	case 0x18:
		command = 'P'
	case 0x1a:
		command = 'D'
	case 0x1c:
		command, param = 'M', amsVolume64(param)
	case 0x1d:
		command = 'C'
	case 0x1e:
		amount := amsVolume64(param & 15)
		switch param >> 4 {
		case 1, 2:
			command, param = "FE"[(param>>4)-1], param|0xf0
		case 10:
			command, param = 'D', (amount<<4)|15
		case 11:
			command, param = 'D', 0xf0|amount
		}
	case 0x20:
		cell.Note = amsRelease
		cell.What |= itfile.ChannelDataFlagNote
		if param > 0 && param <= 15 {
			command, param = 'S', 0xd0|param
		}
	case 0x21, 0x22:
		command = "FE"[number-0x21]
	case 0x2a:
		command = 'W'
	case 0x2c:
		command = 'V'
	}

	if command == 0 {
		return
	}

	if cell.What.HasCommand() {
		prior := byte(cell.Effect) + '@'
		if command == 'D' && cell.EffectParameter == 0 && (prior == 'G' || prior == 'H') {
			command = 'L' - (prior - 'G')
		} else if prior == 'D' && param == 0 && (command == 'G' || command == 'H') {
			command, param = 'L'-(command-'G'), byte(cell.EffectParameter)
		}
	}

	cell.What |= itfile.ChannelDataFlagCommand
	cell.Effect, cell.EffectParameter = channel.Command(command-'@'), channel.DataEffect(param)
}

func amsExtendedMOD(param byte) (byte, byte) {
	value := param & 15
	switch param >> 4 {
	case 1, 2:
		return "FE"[(param>>4)-1], 0xf0 | value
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
	case 8:
		if value != 0 {
			return 'S', param
		}
	case 9:
		return 'Q', value
	case 10:
		return 'D', (value << 4) | 15
	case 11:
		return 'D', 0xf0 | value
	case 12, 13, 14:
		return 'S', param
	}

	return 0, 0
}
