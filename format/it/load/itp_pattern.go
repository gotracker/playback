package load

import (
	"errors"
	"fmt"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/song"
)

func (input *itpReader) patterns(channels uint32, orders []byte) ([]song.Pattern, error) {
	count, named, width := input.number(), input.number(), input.number()
	if count == 0 || count > uint32(index.NextPattern) || uint64(named)*uint64(width) > uint64(len(input.data)) {
		return nil, errors.New("invalid ITP pattern directory")
	}

	input.take(named * width)
	if input.number() != itpCellSize {
		return nil, errors.New("invalid ITP cell size")
	}

	patterns := make([]song.Pattern, count)
	for number := range patterns {
		rows := input.number()
		if rows > 256 {
			return nil, fmt.Errorf("ITP pattern %d exceeds 256 rows", number)
		}

		raw := input.take(rows * channels * itpCellSize)
		if input.err != nil {
			return nil, fmt.Errorf("ITP pattern %d: %w", number, input.err)
		}

		pattern := make(song.Pattern, rows)
		cells := make(layout.Row[period.Hertz], rows*channels)
		for pos := range cells {
			cells[pos] = itpCell(raw[pos*itpCellSize:])
		}

		for row := range pattern {
			end := (row + 1) * int(channels)
			pattern[row] = cells[row*int(channels) : end : end]
		}

		patterns[number] = pattern
	}

	for _, number := range orders {
		if index.Pattern(number) < index.NextPattern && (int(number) >= len(patterns) || len(patterns[number]) == 0) {
			return nil, fmt.Errorf("ITP order references missing pattern %d", number)
		}
	}

	return patterns, nil
}

func itpCell(raw []byte) channel.Data[period.Hertz] {
	var cell channel.Data[period.Hertz]
	pitch, instrument, volcmd, command, value, param := raw[0], raw[1], raw[2], raw[3], raw[4], raw[5]
	switch {
	case pitch == 0xfb || pitch == 0xfc:
		cell.Control = channel.ParameterControl[period.Hertz]{Slot: instrument, Smooth: pitch == 0xfb, Parameter: uint16(volcmd)<<8 | uint16(value), Value: uint16(command)<<8 | uint16(param)}
		return cell
	case pitch >= 1 && pitch <= 120:
		cell.What, cell.Note = itfile.ChannelDataFlagNote, itfile.Note(pitch-1)
	case pitch >= 0xfd:
		cell.What, cell.Note = itfile.ChannelDataFlagNote, itfile.Note(pitch)
	}

	if instrument != 0 {
		cell.What |= itfile.ChannelDataFlagInstrument
		cell.Instrument = instrument
	}

	volumeBase := [...]byte{3: 85, 4: 95, 5: 65, 6: 75, 8: 203, 11: 193, 12: 115, 13: 105}
	switch {
	case volcmd == 1 || volcmd == 2:
		cell.What |= itfile.ChannelDataFlagVolPan
		cell.VolPan = min(value, 64) + (volcmd-1)*128
	case int(volcmd) < len(volumeBase) && volumeBase[volcmd] != 0:
		cell.What |= itfile.ChannelDataFlagVolPan
		cell.VolPan = volumeBase[volcmd] + min(value, 9)
	}

	effects := [...]byte{
		1: 'J', 2: 'F', 3: 'E', 4: 'G', 5: 'H', 6: 'L', 7: 'K', 8: 'R', 9: 'X', 10: 'O', 11: 'D',
		12: 'B', 14: 'C', 15: 'Q', 16: 'A', 17: 'T', 18: 'I', 20: 'S', 21: 'M', 22: 'N', 23: 'V',
		24: 'W', 26: 'U', 27: 'Y', 29: 'P', 31: 'Z', 32: '@' + 0x1c, 33: '@' + 0x1d, 34: '@' + 0x1b,
	}
	var effect byte
	switch {
	case int(command) < len(effects) && effects[command] != 0:
		effect = effects[command]
	case command == 13:
		cell.What |= itfile.ChannelDataFlagVolPan
		cell.VolPan = min(param, 64)
	case command == 19:
		effect, param = itpMODExtended(param)
	case command == 25 && param == 0:
		cell.What |= itfile.ChannelDataFlagNote
		cell.Note = 255
	case command == 28 && (param>>4 == 1 || param>>4 == 2):
		effect, param = 'G'-(param>>4), 0xe0|param&15
	case command == 0 && volcmd == 7:
		effect, param = 'H', value<<4
	case command == 0 && volcmd == 9:
		effect, param = 'P', value&15
	case command == 0 && volcmd == 10:
		effect, param = 'P', value<<4
	case command == 0 && volcmd == 15:
		effect, param = 'O', value
	}

	if effect != 0 {
		cell.What |= itfile.ChannelDataFlagCommand
		cell.Effect, cell.EffectParameter = channel.Command(effect-'@'), channel.DataEffect(param)
	}

	return cell
}

func itpMODExtended(param byte) (byte, byte) {
	command, amount := param>>4, param&15
	switch command {
	case 1:
		return 'F', 0xf0 | amount
	case 2:
		return 'E', 0xf0 | amount
	case 5:
		return 'S', 0x20 | (amount ^ 8)
	case 9:
		return 'Q', amount
	case 10:
		if amount != 0 {
			return 'D', amount<<4 | 15
		}
	case 11:
		if amount != 0 {
			return 'D', 0xf0 | amount
		}
	default:
		codes := [16]byte{3: 1, 4: 3, 6: 11, 7: 4, 8: 8, 12: 12, 13: 13, 14: 14}
		if code := codes[command]; code != 0 {
			return 'S', code<<4 | amount
		}
	}

	return 0, 0
}
