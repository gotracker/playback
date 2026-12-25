package load

import (
	"bytes"
	"encoding/binary"
	"io"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/index"
)

type stpPattern struct {
	id, rows, width int
	raw             []byte
}

func stpPatterns(buf *bytes.Buffer, version, rows int, orders []byte) ([]stpPattern, int, error) {
	word := binary.BigEndian.Uint16
	limit, channels := stpMaxPatterns, 4
	if version == 0 {
		if buf.Len() < 2 {
			return nil, 0, io.ErrUnexpectedEOF
		}

		limit = int(word(buf.Next(2)))
		if limit > stpMaxPatterns {
			return nil, 0, errInvalidModule
		}
	}

	var found [index.NextPattern]bool
	var patterns []stpPattern
	for number := range limit {
		id, width := number, 4
		if version != 0 {
			if buf.Len() < 2 {
				return nil, 0, io.ErrUnexpectedEOF
			}

			id = int(word(buf.Next(2)))
			if id == stpEnd {
				break
			}

			if buf.Len() < 4 {
				return nil, 0, io.ErrUnexpectedEOF
			}

			rows, width = int(word(buf.Next(2))), int(word(buf.Next(2)))
		}

		if id >= len(found) || found[id] || rows < 1 || rows > 256 || width < 1 || width > 64 {
			return nil, 0, errInvalidModule
		}

		size := rows * width * 4
		if buf.Len() < size {
			return nil, 0, io.ErrUnexpectedEOF
		}

		found[id], channels = true, max(channels, width)
		patterns = append(patterns, stpPattern{id: id, rows: rows, width: width, raw: buf.Next(size)})
	}

	for _, order := range orders {
		if int(order) >= len(found) || !found[order] {
			return nil, 0, errInvalidModule
		}
	}

	return patterns, channels, nil
}

func stpEffect(row layout.Row, lane int, command, param byte, fraction *byte) {
	if command >= 0xf0 {
		if timer := int(command&15)<<8 | int(param); timer != 0 {
			setCommand(row, lane, 'T', byte(stpBPM(timer)))
		}

		return
	}

	slide := int(param&15) - int(param>>4)
	level := byte(-slide)
	if slide > 0 {
		level = byte(slide) << 4
	}

	switch command {
	case 0, 1, 2:
		if param != 0 {
			asylumEffect(row, lane, command, param)
		}
	case 3, 4, 9, 10:
		slideType := byte(0x10)
		if command == 4 || command == 10 {
			slideType = 0x20
		}

		asylumEffect(row, lane, 14, slideType|min(param, 15))
	case 5, 6:
		asylumEffect(row, lane, command-4, param)
	case 7:
		setCommand(row, lane, 'V', min(param, 64))
	case 8, 11, 0x1d:
		if slide == 0 {
			return
		}

		if command == 8 {
			if slide > 0 {
				level |= 15
			} else {
				level |= 0xf0
			}

			setCommand(row, lane, 'W', level)
		} else if slide > 0 {
			asylumEffect(row, lane, 14, 0xa0|byte(slide))
		} else {
			asylumEffect(row, lane, 14, 0xb0|byte(-slide))
		}
	case 12:
		setVolume(row, lane, min(param, 64))
	case 13:
		if slide != 0 {
			setCommand(row, lane, 'D', level)
		}
	case 14:
		setCommand(row, lane, 'S', 1-min(param, 1))
	case 15:
		*fraction = param & 15
		setCommand(row, lane, 'A', param>>4)
	case 0x10, 0x11, 0x13:
		setCommand(row, lane, [4]byte{'H', 'R', 0, 'G'}[command-0x10], param)
	case 0x12:
		setCommand(row, lane, 'C', param/10*16+param%10)
	case 0x14:
		setCommand(row, lane, 'B', param)
	case 0x20:
		if param >= 16 {
			setCommand(row, lane, 'D', param>>4)
		} else {
			asylumEffect(row, lane, 14, 0xc0|param)
		}
	case 0x21, 0x22:
		asylumEffect(row, lane, 14, [2]byte{0xd0, 0x90}[command-0x21]|min(15, param))
	case 0x49:
		setCommand(row, lane, 'O', param)
	case 0x4e:
		if param>>4 == 6 || param>>4 == 14 {
			asylumEffect(row, lane, 14, param)
		}
	case 0x4f:
		if param < 32 {
			*fraction = 0
		}

		asylumEffect(row, lane, 15, param)
	}
}
