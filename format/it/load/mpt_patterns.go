package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/song"
)

func readMPTPatterns[TPeriod period.Period](data *layout.Song[TPeriod], raw []byte) error {
	patterns, err := readMPTFields(raw, "mptPc")
	if err != nil {
		return err
	}

	count := patterns.number("num", 2, len(data.Patterns))
	if count < 0 || count > len(data.Patterns) {
		return errors.New("MPTM: invalid pattern count")
	}

	delete(patterns, "num")
	for key := range patterns {
		if len(key) != 2 {
			return fmt.Errorf("MPTM: unsupported pattern key %q", key)
		}

		index := int(binary.LittleEndian.Uint16([]byte(key)))
		if index >= count {
			return fmt.Errorf("MPTM: no IT base for pattern %d", index)
		}

		pattern, err := readMPTFields(patterns.value(key), "mptP")
		if err != nil {
			return err
		}

		for field := range pattern {
			if field != "data" && field != "COL" {
				return fmt.Errorf("MPTM: unsupported pattern %d field %q", index, field)
			}
		}

		if err := overlayMPTPattern[TPeriod](data.Patterns[index], len(data.ChannelSettings), pattern.value("data")); err != nil {
			return fmt.Errorf("MPTM pattern %d: %w", index, err)
		}
	}

	return nil
}

func overlayMPTPattern[TPeriod period.Period](pattern song.Pattern, channels int, raw []byte) error {
	const (
		pc  = 0xfc
		pcs = 0xfb
	)
	input := bytes.NewBuffer(raw)
	previous := make([][6]byte, channels)
	for row, target := range pattern {
		cells := target.(layout.Row[TPeriod])
		last := -1
		for {
			token, err := input.ReadByte()
			if err != nil {
				return fmt.Errorf("missing row %d terminator", row)
			}

			if token == 0 {
				break
			}

			slot := int(token&0x7f) - 1
			if slot <= last || slot >= channels || slot >= len(cells) {
				return fmt.Errorf("invalid channel %d on row %d", slot+1, row)
			}

			last = slot
			cell := &previous[slot]
			if token&0x80 != 0 {
				mask, err := input.ReadByte()
				if err != nil || mask&0xc0 != 0 {
					return fmt.Errorf("invalid or unsupported mask on row %d", row)
				}

				for field := range cell {
					if mask&(1<<field) != 0 {
						cell[field], err = input.ReadByte()
						if err != nil {
							return fmt.Errorf("incomplete row %d: %w", row, err)
						}
					}
				}
			}

			if cell[0] != pc && cell[0] != pcs {
				return fmt.Errorf("unsupported extended note %#x on row %d", cell[0], row)
			}

			control := channel.ParameterControl[TPeriod]{
				Slot:      cell[1],
				Smooth:    cell[0] == pcs,
				Parameter: binary.BigEndian.Uint16(cell[2:]),
				Value:     binary.BigEndian.Uint16(cell[4:]),
			}
			if control.Value > 999 || control.Parameter > 999 {
				return fmt.Errorf("invalid parameter control on row %d", row)
			}

			cells[slot] = channel.Data[TPeriod]{Control: control}
		}
	}

	if input.Len() != 0 {
		return errors.New("data after final row")
	}

	return nil
}
