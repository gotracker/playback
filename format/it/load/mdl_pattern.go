package load

import (
	"encoding/binary"
	"errors"
	"fmt"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/song"
)

const mdlMaxChannels = 32

type mdlPattern struct {
	rows   int
	tracks []byte
}

func readMDLPatterns(version byte, patterns, tracks, setup []byte) ([]song.Pattern, int, error) {
	src := amsReader{data: tracks}
	var bank [][]byte
	if tracks != nil {
		count := int(src.u16())
		if count > len(src.data)/2 {
			return nil, 0, errors.New("MDL: missing tracks")
		}

		bank = make([][]byte, count)
		for number := range bank {
			bank[number] = src.take(int(src.u16()))
		}

		if src.err != nil {
			return nil, 0, src.err
		}
	}

	channels := 1
	for lane, pan := range setup {
		if pan&0x80 == 0 {
			channels = lane + 1
		}
	}

	src = amsReader{data: patterns}
	count := int(src.u8())
	if count == 0 || count > int(index.NextPattern) {
		return nil, 0, errors.New("MDL: invalid pattern count")
	}

	headers := make([]mdlPattern, count)
	for number := range headers {
		lanes, rows := mdlMaxChannels, 64
		if version >= mdlModern {
			lanes, rows = int(src.u8()), int(src.u8())+1
			src.take(16)
		}

		if lanes > mdlMaxChannels {
			return nil, 0, errors.New("MDL: too many pattern channels")
		}

		refs := src.take(lanes * 2)
		if src.err != nil {
			return nil, 0, src.err
		}

		for lane := range lanes {
			track := int(binary.LittleEndian.Uint16(refs[2*lane:]))
			if track > len(bank) {
				return nil, 0, fmt.Errorf("MDL: missing track %d", track)
			}

			if track != 0 {
				channels = max(channels, lane+1)
			}
		}

		headers[number] = mdlPattern{rows: rows, tracks: refs}
	}

	out := make([]song.Pattern, count)
	for number, header := range headers {
		pattern := make(song.Pattern, header.rows)
		for row := range pattern {
			pattern[row] = make(layout.Row[period.Hertz], channels)
		}

		for lane := range min(channels, len(header.tracks)/2) {
			track := int(binary.LittleEndian.Uint16(header.tracks[2*lane:]))
			if track == 0 {
				continue
			}

			if err := readMDLTrack(pattern, lane, bank[track-1]); err != nil {
				return nil, 0, fmt.Errorf("MDL track %d: %w",
					track,
					err)
			}
		}

		out[number] = pattern
	}

	return out, channels, nil
}

func readMDLTrack(pattern song.Pattern, lane int, track []byte) error {
	src := amsReader{data: track}
	var cells [256]channel.Data[period.Hertz]
	var offsets [256]uint16
	for row := 0; row < len(pattern) && len(src.data) != 0; {
		code := src.u8()
		value := int(code >> 2)
		switch code & 3 {
		case 0:
			row += value + 1
		case 1:
			if row == 0 {
				return errors.New("repeat without previous row")
			}

			for range min(value+1, len(pattern)-row) {
				cells[row], offsets[row] = cells[row-1], offsets[row-1]
				row++
			}
		case 2:
			if value >= row {
				return errors.New("invalid row reference")
			}

			cells[row], offsets[row] = cells[value], offsets[value]
			row++
		case 3:
			var fields [6]byte
			for field := range fields {
				if value&(1<<field) != 0 {
					fields[field] = src.u8()
				}
			}

			if src.err != nil {
				return src.err
			}

			cell := &cells[row]
			if key := fields[0]; key != 0 {
				cell.What |= itfile.ChannelDataFlagNote
				cell.Note = itfile.Note(key - 1)
				if key > 120 {
					cell.Note = 255
				}
			}

			if fields[1] != 0 {
				cell.What |= itfile.ChannelDataFlagInstrument
				cell.Instrument = fields[1]
			}

			offsets[row] = applyMDLEffects(cell, fields[2], fields[3], fields[4], fields[5])
			row++
		}
	}

	for row := range pattern {
		extra, extended := pattern[row].(*mdlPlaybackRow)
		if !extended {
			base := pattern[row].(layout.Row[period.Hertz])
			base[lane] = cells[row]
			if offsets[row] == 0 {
				continue
			}

			extra = &mdlPlaybackRow{Row: base}
			pattern[row] = extra
		}

		extra.Row[lane], extra.offsets[lane] = cells[row], offsets[row]
	}

	return nil
}
