package load

import (
	"errors"
	"io"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/song"
)

const (
	imfMT2MaxRows  = 256
	imfMT2MaxCells = 1 << 20
)

func newIMFMT2Pattern(rows, channels int, remaining *int) (song.Pattern, error) {
	if rows < 1 || rows > imfMT2MaxRows || rows*channels > *remaining {
		return nil, errors.New("invalid or oversized pattern")
	}

	*remaining -= rows * channels
	pattern := make(song.Pattern, rows)
	bank := make(layout.Row[period.Hertz], rows*channels)
	for row := range pattern {
		pattern[row] = bank[:channels:channels]
		bank = bank[channels:]
	}

	return pattern, nil
}

type imfRow struct {
	layout.Row[period.Hertz]
	second [32]mdlEffect
}

func (row *imfRow) PlaybackChannel(lane int) song.ChannelData[volume.Volume] {
	if effect := row.second[lane]; effect.command != 0 {
		return imfCell{Data: row.Row[lane], second: effect}
	}

	return row.Row.PlaybackChannel(lane)
}

func (header *imfHeader) pattern(src *amsReader, channels int, remaining *int) (song.Pattern, error) {
	length, rows := int(src.u16()), int(src.u16())
	block := amsReader{data: src.take(length - 4)}
	if src.err != nil || len(block.data) < rows {
		return nil, io.ErrUnexpectedEOF
	}

	pattern, err := newIMFMT2Pattern(rows, channels, remaining)
	if err != nil {
		return nil, err
	}

	for row := range pattern {
		cells := pattern[row].(layout.Row[period.Hertz])
		var extra *imfRow
		for {
			mask := block.u8()
			if mask == 0 {
				if block.err != nil {
					return nil, block.err
				}

				break
			}

			lane := int(mask & 31)
			var key, number byte
			if mask&0x20 != 0 {
				key, number = block.u8(), block.u8()
			}

			var effects [2]mdlEffect
			for column := range effects {
				if mask&(0x40<<column) != 0 {
					effects[column] = imfEffect(block.u8(), block.u8())
				}
			}

			if header.Channels[lane].Status == imfDisabled {
				continue
			}

			cell := &cells[lane]
			if mask&0x20 != 0 {
				if key == 0xa0 {
					cell.What |= itfile.ChannelDataFlagNote
					cell.Note = 255
				} else if key < 0x90 && key&15 < 12 {
					cell.What |= itfile.ChannelDataFlagNote
					cell.Note = itfile.Note((key>>4)*12 + (key & 15) + 12)
				}

				if number != 0 {
					cell.What |= itfile.ChannelDataFlagInstrument
					cell.Instrument = number
				}
			}

			for column, effect := range effects {
				if effect.command == 'q' {
					cell.What |= itfile.ChannelDataFlagNote
					cell.Note = 255
					effects[column] = mdlEffect{}
					if effect.param != 0 {
						effects[column] = mdlEffect{'S', 0xd0 | min(effect.param, 15)}
					}
				}
			}

			first, second := effects[0], effects[1]
			if first.command == 0 || first.command == second.command && first.command != 'S' {
				first, second = second, mdlEffect{}
			} else if second.command == 'v' {
				first, second = second, first
			}

			if second.command == 0 {
				first.write(cell)
			} else if value, ok := first.volumeColumn(false); ok {
				cell.What |= itfile.ChannelDataFlagVolPan
				cell.VolPan = value
				second.write(cell)
			} else if value, ok := second.volumeColumn(false); ok {
				cell.What |= itfile.ChannelDataFlagVolPan
				cell.VolPan = value
				first.write(cell)
			} else {
				first.write(cell)
				if extra == nil {
					extra = &imfRow{Row: cells}
					pattern[row] = extra
				}

				extra.second[lane] = second
			}
		}
	}

	return pattern, nil
}

func imfEffect(code, param byte) mdlEffect {
	const commands = " ATGLHKURJXPvDD " + "  FEFEZZO  QIBCVWS"
	if int(code) >= len(commands) {
		return mdlEffect{}
	}

	command := commands[code]
	low := param & 15
	switch code {
	case 0x0e:
		if param >= 16 {
			param = min(param>>4, 14)<<4 | 15
		} else if param != 0 {
			param = 0xf0 | min(param, 14)
		}
	case 0x0f:
		const microTuning = 0x1e
		return mdlEffect{'@' + microTuning, param ^ 0x80}
	case 0x14, 0x15:
		if param >= 16 {
			param = 0xf0 | param>>4
		} else {
			param |= 0xe0
		}
	case 0x16:
		param = (255 - param) / 2
	case 0x17:
		param = 0x80 | low
	case 0x1a:
		return mdlEffect{'q', param}
	case 0x1f:
		param = min(param, 64) * 2
	case 0x21:
		switch param >> 4 {
		case 0, 12, 13:
		case 3:
			param = 0x10 | low
		case 5:
			param = 0x30 | low
		case 8:
			param = 0x40 | low
		case 10:
			param = 0xb0 | low
		case 11:
			param = 0xe0 | low
		case 14:
			if low > 3 {
				return mdlEffect{}
			}

			param = [...]byte{0x77, 0x77, 0x79, 0x7b}[low]
		default:
			return mdlEffect{}
		}
	}

	if command == ' ' {
		return mdlEffect{}
	}

	return mdlEffect{command, param}
}
