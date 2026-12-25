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

const (
	plmPatternHeader = 32
	plmCellSize      = 5
	plmMaxWrites     = 8 << 20
)

func plmTimeline(data, placements, pointers []byte, channels int, lengths *[256]int) ([]song.Pattern, error) {
	patterns := make([][]byte, len(pointers)/4)
	for number := range patterns {
		offset := binary.LittleEndian.Uint32(pointers[number*4:])
		if offset == 0 {
			continue
		}

		if offset > uint32(len(data)) || len(data)-int(offset) < plmPatternHeader {
			return nil, io.ErrUnexpectedEOF
		}

		source := data[offset:]
		size := plmPatternHeader + int(source[4])*int(source[5])*plmCellSize
		if size > len(source) {
			return nil, io.ErrUnexpectedEOF
		}

		patterns[number] = source[:size]
	}

	var end, writes int
	for offset := 0; offset < len(placements); offset += 4 {
		item := placements[offset:]
		if int(item[3]) >= len(patterns) || int(item[2]) >= channels {
			return nil, errors.New("PLM: invalid pattern placement")
		}

		pattern := patterns[item[3]]
		if len(pattern) == 0 || pattern[4] == 0 {
			continue
		}

		end = max(end, int(binary.LittleEndian.Uint16(item))+int(pattern[4]))
		writes += int(pattern[4]) * min(int(pattern[5]), channels-int(item[2]))
		if writes > plmMaxWrites {
			return nil, errors.New("PLM: too many placed cells")
		}
	}

	rowsPerPattern := 64
	for rowsPerPattern < 256 && end > rowsPerPattern*int(index.NextPattern) {
		rowsPerPattern *= 2
	}

	if end == 0 || end > rowsPerPattern*int(index.NextPattern) {
		return nil, errors.New("PLM: invalid timeline length")
	}

	rows := make(song.Pattern, end)
	relative := make([]uint32, end)
	for row := range rows {
		rows[row] = make(layout.Row[period.Hertz], channels+1)
	}

	for offset := 0; offset < len(placements); offset += 4 {
		item := placements[offset:]
		pattern := patterns[item[3]]
		if len(pattern) == 0 {
			continue
		}

		start, first := int(binary.LittleEndian.Uint16(item)), int(item[2])
		length, width := int(pattern[4]), int(pattern[5])
		var notes [32]itfile.Note
		for line := range length {
			row := rows[start+line].(layout.Row[period.Hertz])
			for lane := range min(width, channels-first) {
				source := pattern[plmPatternHeader+(line*width+lane)*plmCellSize:]
				var cell channel.Data[period.Hertz]
				if key := source[0]; key != 0 && key < 0x90 {
					cell.What |= itfile.ChannelDataFlagNote
					cell.Note = itfile.Note(min((key>>4)*12+(key&15)+12, 119))
					notes[lane] = cell.Note
				} else if (source[3] == 13 || source[3] == 22) && notes[lane] != 0 {
					cell.What |= itfile.ChannelDataFlagNote
					cell.Note = notes[lane]
				}

				if source[1] != 0 {
					cell.What |= itfile.ChannelDataFlagInstrument
					cell.Instrument = source[1]
				}

				if source[2] != 0xff {
					mdlEffect{'v', source[2]}.write(&cell)
				}

				command, param := source[3], source[4]
				relative[start+line] &^= 1 << (first + lane)
				if command == 22 {
					relative[start+line] |= 1 << (first + lane)
					cell.EffectParameter = channel.DataEffect(param)
				}

				if command == 11 || command == 12 {
					target := start + length
					if command == 11 {
						if int(param)*4 >= len(placements) {
							return nil, errors.New("PLM: invalid jump target")
						}

						target = int(binary.LittleEndian.Uint16(placements[int(param)*4:]))
					}

					if target > end {
						return nil, errors.New("PLM: jump past timeline")
					}

					mdlEffect{'B', byte(target / rowsPerPattern)}.write(&cell)
					mdlEffect{'C', byte(target % rowsPerPattern)}.write(&row[channels])
				} else {
					plmEffect(command, param).write(&cell)
				}

				row[first+lane] = cell
			}
		}
	}

	var instruments [32]byte
	for line, source := range rows {
		row := source.(layout.Row[period.Hertz])
		var starts map[int]int
		for lane, cell := range row[:channels] {
			if cell.HasInstrument() {
				instruments[lane] = cell.Instrument
			}

			if relative[line]&(1<<lane) != 0 {
				if starts == nil {
					starts = make(map[int]int)
				}

				starts[lane] = int(int64(lengths[instruments[lane]]) * int64(cell.EffectParameter) / 256)
			}
		}

		if starts != nil {
			rows[line] = &sampleStartRow{Row: row, starts: starts}
		}
	}

	var timeline []song.Pattern
	for len(rows) > 0 {
		count := min(rowsPerPattern, len(rows))
		timeline = append(timeline, rows[:count:count])
		rows = rows[count:]
	}

	return timeline, nil
}

func plmEffect(number, param byte) mdlEffect {
	const commands = "\x00FEGDRHSSTA\x00\x00OSQSSSUKL"
	if int(number) >= len(commands) {
		return mdlEffect{}
	}

	switch number {
	case 4, 20, 21:
		if param>>4 != 0 && param>>4 != 15 && param&15 != 0 {
			param |= 15
		}
	case 7:
		param = 0x40 | (param & 3)
	case 8:
		param = 0x30 | (param & 3)
	case 14:
		param = 0x80 | (param & 15)
	case 16, 17, 18:
		param = [...]byte{0xd0, 0xc0, 0xe0}[number-16] | min(param, 15)
	}

	return mdlEffect{commands[number], param}
}
