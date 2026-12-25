package load

import (
	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/song"
)

type medCell = channel.Data[period.Hertz]

func medCommand(cell *medCell, effect, value byte) {
	cell.What |= itfile.ChannelDataFlagCommand
	cell.Effect = channel.Command(effect - '@')
	cell.EffectParameter = channel.DataEffect(value)
}

func medTempoChange(pattern song.Pattern, line, preferred, bpm int) {
	const extension = '@' + 0x1b
	row := pattern[line].(layout.Row[period.Hertz])
	bpm = min(max(bpm, 32), song.MaxExtendedBPM)
	var next layout.Row[period.Hertz]
	if bpm > 255 && line+1 < len(pattern) {
		next = pattern[line+1].(layout.Row[period.Hertz])
	}

	for offset := range row {
		lane := (preferred + offset) % len(row)
		if row[lane].What.HasCommand() || next != nil && next[lane].What.HasCommand() {
			continue
		}

		if next != nil {
			medCommand(&next[lane], extension, byte(bpm))
			bpm >>= 8
		}

		medCommand(&row[lane], 'T', byte(min(bpm, 255)))
		return
	}

	medCommand(&row[preferred], 'T', byte(min(bpm, 255)))
}

func (module *medSong) effect(cell *medCell, command, param byte, extra []byte, position int) {
	if command == 0 && param == 0 {
		return
	}

	nibble := min(param, 15)
	switch command {
	case 0, 1, 2, 3, 4, 5, 6, 7, 10, 11, 13:
		if param == 0 {
			switch command {
			case 1, 2, 10, 13:
				return
			case 5, 6:
				command -= 2
			}
		}

		if command == 4 {
			param = param&0xf0 | min(15, (param&15)*2)
		}

		const commands = "JFEGHLKR  DB D"
		medCommand(cell, commands[command], param)

	case 0x09:
		if param > 0 && param <= 32 {
			medCommand(cell, 'A', param)
		}

	case 0x0c:
		if module.settings[263]&medHexVolume == 0 {
			if param >= 0x99 {
				return
			}

			param = (param>>4)*10 + (param & 15)
		} else {
			param &= 127
			if extra != nil {
				param = (param + 1) / 2
			}
		}

		cell.What |= itfile.ChannelDataFlagVolPan
		cell.VolPan = min(param, 64)

	case 0x0f:
		switch param {
		case 0:
			medCommand(cell, 'C', 0)
		case 0xf1:
			medCommand(cell, 'Q', 3)
		case 0xf2:
			medCommand(cell, 'S', 0xd3)
		case 0xf3:
			medCommand(cell, 'Q', 2)
		case 0xff:
			if !cell.HasNote() {
				cell.What |= itfile.ChannelDataFlagNote
				cell.Note = medNoteCut
			}
		}

	case 0x11, 0x12:
		medCommand(cell, 'F'-(command-0x11), 0xf0|nibble)
	case 0x14:
		medCommand(cell, 'H', param)
	case 0x15:
		medCommand(cell, 'S', 0x20|(param&15)^8)
	case 0x16:
		medCommand(cell, 'S', 0xb0|nibble)
	case 0x18:
		medCommand(cell, 'S', 0xc0|nibble)
	case 0x19:
		medCommand(cell, 'O', param)
	case 0x1a:
		medCommand(cell, 'D', nibble<<4|15)
	case 0x1b:
		medCommand(cell, 'D', 0xf0|nibble)
	case 0x1d:
		medCommand(cell, 'C', param)
	case 0x1e:
		medCommand(cell, 'S', 0xe0|nibble)
	case 0x1f:
		if param>>4 != 0 {
			medCommand(cell, 'S', 0xd0|param>>4)
		} else if param != 0 {
			medCommand(cell, 'Q', param)
		}

	case 0x29:
		if extra != nil && extra[position] != 0 && cell.Instrument != 0 && cell.Instrument <= module.settings[283] {
			medRelativeOffset(module, cell, param, extra[position])
		}

	case 0x2e:
		pan := int(int8(param))
		if pan >= -16 && pan <= 16 {
			medCommand(cell, 'X', byte(min(255, (pan+16)*8)))
		}
	}
}

func medRelativeOffset(module *medSong, cell *medCell, numerator, denominator byte) {
	pointers := medRange(module.data, medOffset(module.header[24:]), int(cell.Instrument)*4)
	if pointers == nil {
		return
	}

	header := medRange(module.data, medOffset(pointers[len(pointers)-4:]), 6)
	if header == nil || medWord(header[4:]) != 0 {
		return
	}

	length := medOffset(header)
	if length > 0 && length <= len(module.data) {
		offset := int64(length) * int64(numerator) / int64(denominator) / 256
		if offset > 0 {
			medCommand(cell, 'O', byte(min(offset, 255)))
		}
	}
}
