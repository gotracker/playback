package load

import (
	"errors"
	"fmt"
	"io"
	"slices"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/song"
)

const (
	medMaxPages = 16
	medNoteCut  = 254
)

type medBlock struct {
	tracks int
	rows   int
	cells  []byte
	pages  [][]byte
	extra  []byte
}

func (module *medSong) block(number int) (medBlock, error) {
	var block medBlock
	offset := medOffset(module.blocks[number*4:])
	headerSize, width := 8, 4
	if module.version == 0 {
		headerSize, width = 2, 3
	}

	header := medRange(module.data, offset, headerSize)
	if header == nil {
		return block, errors.New("invalid block pointer")
	}

	var infoOffset int
	if module.version == 0 {
		block.tracks, block.rows = int(header[0]), int(header[1])+1
	} else {
		block.tracks, block.rows = medWord(header), medWord(header[2:])+1
		infoOffset = medOffset(header[4:])
	}

	if block.tracks < 1 || block.tracks > medMaxTracks || block.rows > medMaxRows {
		return block, errors.New("unsupported block dimensions")
	}

	count := block.tracks * block.rows
	block.cells = medRange(module.data, offset+headerSize, count*width)
	if block.cells == nil {
		return block, io.ErrUnexpectedEOF
	}

	if infoOffset == 0 {
		return block, nil
	}

	const infoSize = 36
	info := medRange(module.data, infoOffset, infoSize)
	if info == nil {
		return block, errors.New("invalid block info")
	}

	if table := medOffset(info[12:]); table != 0 {
		fields := medRange(module.data, table, 4)
		if fields == nil || medWord(fields) > medMaxPages {
			return block, errors.New("invalid command page count")
		}

		pointers := medRange(module.data, table+4, medWord(fields)*4)
		if pointers == nil {
			return block, errors.New("truncated page table")
		}

		for page := range medWord(fields) {
			position := medOffset(pointers[page*4:])
			commands := medRange(module.data, position, count*2)
			if position != 0 && commands == nil {
				return block, errors.New("invalid command page")
			}

			block.pages = append(block.pages, commands)
		}
	}

	if table := medOffset(info[16:]); table != 0 {
		pointer := medRange(module.data, table, 4)
		if pointer == nil {
			return block, errors.New("invalid extension table")
		}

		block.extra = medRange(module.data, medOffset(pointer), count*(1+len(block.pages)))
		if block.extra == nil {
			return block, errors.New("invalid command extensions")
		}
	}

	return block, nil
}

func (module *medSong) patterns(orders *medOrders) ([]song.Pattern, int, error) {
	channels := 4
	if module.version >= 2 {
		tracks := medWord(module.settings[16:])
		if tracks < 1 || tracks > medMaxTracks {
			return nil, 0, errors.New("MED: invalid track count")
		}

		channels = max(channels, tracks)
	}

	const maxEvents = 8 << 20
	var events int
	blocks := make([]medBlock, len(orders.blocks))
	for slot, number := range orders.blocks {
		block, err := module.block(number)
		if err != nil {
			return nil, 0, fmt.Errorf("MED block %d: %w",
				number,
				err)
		}

		events += block.rows * block.tracks * (1 + len(block.pages))
		if events > maxEvents {
			return nil, 0, errors.New("MED: command budget exceeded")
		}

		channels = max(channels, block.tracks)
		blocks[slot] = block
	}

	patterns := make([]song.Pattern, len(blocks))
	for slot, block := range blocks {
		patterns[slot] = module.pattern(block, channels)
	}

	for position := range orders.list {
		target, jump := orders.jumps[position]
		if !jump || target == position+1 {
			continue
		}

		if len(patterns) >= int(index.NextPattern) {
			return nil, 0, errors.New("MED: no pattern slot for sequence jump")
		}

		var pattern song.Pattern
		if position > 0 && int(orders.list[position-1]) < len(patterns) {
			position--
			pattern = slices.Clone(patterns[orders.list[position]])
			last := len(pattern) - 1
			pattern[last] = slices.Clone(pattern[last].(layout.Row[period.Hertz]))
		} else {
			pattern = song.Pattern{make(layout.Row[period.Hertz], channels)}
		}

		row := pattern[len(pattern)-1].(layout.Row[period.Hertz])
		lane := slices.IndexFunc(row, func(cell medCell) bool { return !cell.What.HasCommand() })
		if lane < 0 {
			return nil, 0, errors.New("MED: no free command for sequence jump")
		}

		medCommand(&row[lane], 'B', byte(target))
		orders.list[position] = byte(len(patterns))
		patterns = append(patterns, pattern)
	}

	for _, pattern := range patterns {
		for line, target := range pattern {
			row := target.(layout.Row[period.Hertz])
			for _, cell := range row {
				if cell.Effect == medRelativeOffset {
					pattern[line] = &medOffsetRow{Row: row}
					break
				}
			}
		}
	}

	return patterns, channels, nil
}

func (module *medSong) pattern(block medBlock, channels int) song.Pattern {
	transpose := 47 + int(int8(module.settings[262]))
	if module.version == 3 {
		transpose -= 24
	}

	pattern := make(song.Pattern, block.rows)
	for line := len(pattern) - 1; line >= 0; line-- {
		row := make(layout.Row[period.Hertz], channels)
		pattern[line] = row
		var tempo, tempoLane int
		for lane := range block.tracks {
			position := line*block.tracks + lane
			cell := &row[lane]
			var pitch, inst, command, param byte
			if module.version == 0 {
				raw := block.cells[position*3:]
				pitch = raw[0] & 63
				inst = raw[1]>>4 | (raw[0]&0x80)>>3 | (raw[0]&0x40)>>1
				command, param = raw[1]&15, raw[2]
			} else {
				raw := block.cells[position*4:]
				pitch, inst = raw[0]&127, raw[1]&63
				command, param = raw[2], raw[3]
				if raw[0] == 0x80 {
					cell.What |= itfile.ChannelDataFlagNote
					cell.Note = medNoteCut
				}
			}

			if key := int(pitch) + transpose; pitch != 0 && key >= 0 {
				if key >= 132 && block.extra == nil {
					key -= 108
				}

				for key >= 120 {
					key -= 12
				}

				cell.What |= itfile.ChannelDataFlagNote
				cell.Note = itfile.Note(key)
			}

			if inst != 0 {
				cell.What |= itfile.ChannelDataFlagInstrument
				cell.Instrument = inst
			}

			for page := range len(block.pages) + 1 {
				if page != 0 {
					commands := block.pages[page-1]
					if commands == nil {
						continue
					}

					command, param = commands[position*2], commands[position*2+1]
				}

				if command == 0x0f && param > 0 && param <= 0xf0 {
					tempo, tempoLane = 112, lane
					if param >= 3 {
						tempo = medBPM(int(param), module.settings[263], module.settings[264])
					}

					continue
				}

				extra := position + page*block.rows*block.tracks
				module.effect(cell, command, param, block.extra, extra)
			}
		}

		if tempo > 0 {
			medTempoChange(pattern, line, tempoLane, tempo)
		}
	}

	return pattern
}
