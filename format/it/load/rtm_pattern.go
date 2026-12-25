package load

import (
	"encoding/binary"
	"errors"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/song"
)

func rtmPattern(src *amsReader, channels int, remaining *int) (song.Pattern, error) {
	_, header, err := rtmObject(src, "RTND", 9)
	if err != nil {
		return nil, err
	}

	rows := int(binary.LittleEndian.Uint16(header[3:]))
	packed := binary.LittleEndian.Uint32(header[5:])
	if int(header[2]) > channels || packed > uint32(len(src.data)) {
		return nil, errors.New("invalid track count or packed size")
	}

	pattern, err := newIMFMT2Pattern(rows, channels, remaining)
	if err != nil {
		return nil, err
	}

	block := amsReader{data: src.take(int(packed))}
	for number := range pattern {
		cells := pattern[number].(layout.Row[period.Hertz])
		var extra *imfRow
		for lane := 0; len(block.data) != 0; lane++ {
			mask := block.u8()
			if mask == 0 {
				break
			}

			if mask&1 != 0 {
				lane = int(block.u8())
			}

			if lane >= channels || mask&0x80 != 0 {
				return nil, errors.New("invalid pattern channel or field mask")
			}

			cell := &cells[lane]
			if mask&2 != 0 {
				key := block.u8()
				if key == 0xfe {
					cell.What |= itfile.ChannelDataFlagNote
					cell.Note = 255
				} else if key < 120 {
					cell.What |= itfile.ChannelDataFlagNote
					cell.Note = itfile.Note(key + 12)
				}
			}

			if mask&4 != 0 {
				cell.Instrument = block.u8()
				cell.What |= itfile.ChannelDataFlagInstrument
			}

			var fields [4]byte
			for field := range fields {
				if mask&(8<<field) != 0 {
					fields[field] = block.u8()
				}
			}

			if block.err != nil {
				return nil, block.err
			}

			first, second := rtmEffect(fields[0], fields[1]), rtmEffect(fields[2], fields[3])
			if first.command == 'q' || second.command == 'q' {
				cell.What |= itfile.ChannelDataFlagNote
				cell.Note = 255
				for _, effect := range []*mdlEffect{&first, &second} {
					if effect.command == 'q' {
						effect.command = 0
						if effect.param != 0 {
							*effect = mdlEffect{'S', 0xd0 | min(effect.param, 15)}
						}
					}
				}
			}

			if other := writeMDLDBMEffects(cell, first, second); other.command != 0 {
				if extra == nil {
					extra = &imfRow{Row: cells}
					pattern[number] = extra
				}

				extra.second[lane] = other
			}
		}
	}

	return pattern, nil
}

func rtmEffect(code, param byte) mdlEffect {
	const commands = "JFEGHLKRXODBvC T"
	switch code {
	case 0:
		if param == 0 {
			return mdlEffect{}
		}
	case 8:
		param = byte(min(255, int(param)*2))
	case 13:
		param = (param>>4)*10 + param&15
	case 14:
		command, value := galaxyExtendedEffect(param)
		if command == ' ' {
			return mdlEffect{}
		}

		return mdlEffect{command, value}
	case 15:
		if param < 32 {
			return mdlEffect{'A', param}
		}
	case 16:
		return mdlEffect{'V', min(param, 64) * 2}
	case 17:
		return mdlEffect{'W', param}
	case 20:
		return mdlEffect{'q', param}
	case 25:
		return mdlEffect{'P', param<<4 | param>>4}
	case 27:
		return mdlEffect{'Q', param}
	case 28:
		if param>>4 == 10 {
			return mdlEffect{'S', param}
		}
	case 29:
		return mdlEffect{'I', param}
	case 33:
		if high := param >> 4; high == 1 || high == 2 {
			return mdlEffect{" FE"[high], 0xe0 | param&15}
		}
	case 36, 37, 38, 39, 40:
		return mdlEffect{"DFEKA"[code-36], param}
	}

	if int(code) < len(commands) {
		return mdlEffect{commands[code], param}
	}

	return mdlEffect{}
}
