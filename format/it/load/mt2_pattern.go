package load

import (
	"encoding/binary"
	"errors"
	"io"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/song"
)

func (header *mt2Header) pattern(src *amsReader, channels int, remaining *int) (song.Pattern, bool, error) {
	rows, size := int(src.u16()), src.u32()
	block := amsReader{data: src.take(int(size))}
	src.take(int(size & 1))
	if src.err != nil {
		return nil, false, src.err
	}

	pattern, err := newIMFMT2Pattern(rows, channels, remaining)
	if err != nil || size == 0 {
		return pattern, false, err
	}

	var legacy bool
	lanes := int(header.Channels)
	if header.Flags&mt2Packed == 0 {
		if len(block.data) < rows*lanes*7 {
			return nil, false, io.ErrUnexpectedEOF
		}

		for _, row := range pattern {
			cells := row.(layout.Row[period.Hertz])
			for lane := range lanes {
				legacy = mt2Event(&cells[lane], block.take(7)) || legacy
			}
		}

		return pattern, legacy, nil
	}

	for offset := 0; offset < rows*lanes && len(block.data) > 0; {
		mask, copies := block.u8(), 1
		if mask == 0xff {
			copies, mask = int(block.u8())+1, block.u8()
		}

		var event [7]byte
		for field := range event {
			if mask&(1<<field) != 0 {
				event[field] = block.u8()
			}
		}

		if block.err != nil {
			return nil, false, block.err
		}

		if mask&0x7f != 0 {
			row, lane := offset%rows, offset/rows
			var cell channel.Data[period.Hertz]
			legacy = mt2Event(&cell, event[:]) || legacy
			for delta := range min(copies, rows-row) {
				pattern[row+delta].(layout.Row[period.Hertz])[lane] = cell
			}
		}

		offset += copies
	}

	return pattern, legacy, nil
}

func mt2Event(cell *channel.Data[period.Hertz], event []byte) bool {
	key, number, level, pan := event[0], event[1], event[2], event[3]
	if key != 0 {
		cell.What |= itfile.ChannelDataFlagNote
		cell.Note = itfile.Note(key + 11)
		if key > 96 {
			cell.Note = 255
		}
	}

	if number != 0 {
		cell.What |= itfile.ChannelDataFlagInstrument
		cell.Instrument = number
	}

	switch {
	case level >= 0x10 && level <= 0x90:
		cell.What |= itfile.ChannelDataFlagVolPan
		cell.VolPan = (level - 0x10) / 2
	case level >= 0xa0 && level < 0xe0:
		base := [...]byte{95, 85, 75, 65}
		cell.What |= itfile.ChannelDataFlagVolPan
		cell.VolPan = base[(level>>4)-10] + min(level&15, 9)
	}

	code, low, high := event[4], event[5], event[6]
	var legacy bool
	var effect mdlEffect
	switch code {
	case 0:
		legacy = high == 0x0f
		if high == 8 {
			effect = mdlEffect{'X', low}
		} else {
			galaxyEffect(cell, high, low)
		}
	case 1, 2, 3:
		effect = mdlEffect{" FEG"[code], byte(min(int(high)<<4|int(low>>4), 255))}
	case 4:
		effect = mdlEffect{'H', high&0xf0 | low>>4}
	case 8:
		if low != 0 {
			effect = mdlEffect{'X', low}
		} else if high == 1 || high == 2 {
			effect = mdlEffect{'S', 0x91}
		}
	case 0x0c:
		effect = mdlEffect{'v', high / 2}
	case 0x0f:
		if high != 0 {
			effect = mdlEffect{'T', high}
		} else {
			effect = mdlEffect{'A', low & 15}
		}
	case 0x10:
		if high >= 1 && high <= 26 {
			effect = mdlEffect{'@' + high, low}
			legacy = high == 1 || high == 20
		}
	case 0x1d:
		effect = mdlEffect{'I', low}
	case 0x20:
		effect = mdlEffect{'Z', high >> 1}
	case 0x22:
		effect = mdlEffect{'Z', (high & 0xf0) >> 1}
	case 0x24:
		effect = mdlEffect{'S', 0x9f}
	case 0x80:
		effect = mdlEffect{'M', high / 4}
	case 0x9d:
		if low != 0 {
			effect = mdlEffect{'S', 0xd0 | min(low, 15)}
		} else if high >= 8 {
			effect = mdlEffect{'O', high & 0xf8}
		}
	}

	effect.write(cell)
	if pan != 0 {
		if !cell.What.HasCommand() {
			mdlEffect{'X', pan}.write(cell)
		} else if !cell.What.HasVolPan() {
			cell.What |= itfile.ChannelDataFlagVolPan
			cell.VolPan = 128 + pan/4
		}
	}

	return legacy
}

func mt2DrumPatterns(src *amsReader, count int) ([][]byte, error) {
	if count > 256 {
		return nil, errors.New("MT2: excessive drum pattern count")
	}

	patterns := make([][]byte, count)
	for number := range patterns {
		rows := int(src.u16())
		if rows > imfMT2MaxRows {
			return nil, errors.New("MT2: excessive drum pattern length")
		}

		patterns[number] = src.take(rows * 4 * mt2DrumLanes)
	}

	return patterns, src.err
}

func (header *mt2Header) addDrums(src *amsReader, drums []byte, loaded *layout.Song[period.Hertz], remaining *int) error {
	parts, err := mt2DrumPatterns(src, int(binary.LittleEndian.Uint16(drums)))
	if err != nil {
		return err
	}

	lanes := int(header.Channels)
	used := make([]bool, header.Patterns)
	variants := make(map[[2]byte]index.Pattern)
	for position, original := range loaded.OrderList {
		part := drums[18+position]
		pair := [2]byte{byte(original), part}
		if number, exists := variants[pair]; exists {
			loaded.OrderList[position] = number
			continue
		}

		pattern := loaded.Patterns[original]
		if used[original] {
			if len(loaded.Patterns) >= int(index.NextPattern) {
				return errors.New("MT2: too many drum pattern variants")
			}

			clone, err := newIMFMT2Pattern(len(pattern), lanes+mt2DrumLanes, remaining)
			if err != nil {
				return err
			}

			for row := range clone {
				copy(clone[row].(layout.Row[period.Hertz]), pattern[row].(layout.Row[period.Hertz])[:lanes])
			}

			pattern = clone
			loaded.OrderList[position] = index.Pattern(len(loaded.Patterns))
			loaded.Patterns = append(loaded.Patterns, pattern)
		}

		used[original] = true
		variants[pair] = loaded.OrderList[position]
		if int(part) >= len(parts) {
			continue
		}

		data := parts[part]
		for row := range min(len(pattern), len(data)/(4*mt2DrumLanes)) {
			cells := pattern[row].(layout.Row[period.Hertz])[lanes:]
			for lane := range cells {
				flags, level := data[0], data[1]
				data = data[4:]
				if flags&0x80 == 0 {
					continue
				}

				cell := &cells[lane]
				cell.What = itfile.ChannelDataFlagNote | itfile.ChannelDataFlagInstrument | itfile.ChannelDataFlagVolPan
				cell.Note, cell.Instrument = mt2MiddleC, byte(int(header.Instruments)+lane+1)
				cell.VolPan = byte((int(level) + 3) / 4)
				if delay := flags & 31; delay != 0 {
					mdlEffect{'S', 0xd0 | min(delay, 15)}.write(cell)
				}
			}
		}
	}

	return nil
}
