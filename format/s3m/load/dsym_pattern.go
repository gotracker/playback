package load

import (
	"encoding/binary"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/song"
)

type dsymRow struct {
	layout.Row
	extra map[int]song.ChannelData[volume.Volume]
}

func (row *dsymRow) PlaybackChannel(lane int) song.ChannelData[volume.Volume] {
	if cell := row.extra[lane]; cell != nil {
		return cell
	}

	return row.Row.PlaybackChannel(lane)
}

func dsymPattern(sequence, tracks, allowed []byte, order int) song.Pattern {
	channels := len(sequence) / 2
	pattern := importedPattern(dsymRows, channels)
	var lanes [8][]byte
	for lane := range channels {
		offset := int(binary.LittleEndian.Uint16(sequence[lane*2:])) * dsymTrackSize
		if offset < len(tracks) {
			lanes[lane] = tracks[offset : offset+dsymTrackSize]
		}
	}

	for number, target := range pattern {
		row := target.(layout.Row)
		var extra map[int]song.ChannelData[volume.Volume]
		var jump bool
		for lane := range row {
			if lanes[lane] == nil {
				continue
			}

			event := lanes[lane][number*4:]
			pitch := event[0] & 63
			id := event[0]>>6 | (event[1]&15)<<2
			if pitch != 0 || id != 0 {
				note := s3mfile.EmptyNote
				if pitch != 0 {
					note = amfPitch(35 + int(pitch))
				}

				setNote(row, lane, note, id)
			}

			command := event[1]>>6 | (event[2]&15)<<2
			param := int(event[2]>>4) | int(event[3])<<4
			if allowed[command/8]&(1<<(command%8)) == 0 || command == 0 && param == 0 {
				continue
			}

			jump = jump || command == 0x2b
			if cell := dsymEffect(row, lane, command, param); cell != nil {
				if extra == nil {
					extra = make(map[int]song.ChannelData[volume.Volume])
				}

				extra[lane] = cell
			}
		}

		if jump {
			for lane := range row {
				if !row[lane].HasCommand() && extra[lane] == nil {
					setCommand(row, lane, 'B', byte(order))
					break
				}
			}
		}

		if extra != nil {
			pattern[number] = &dsymRow{Row: row, extra: extra}
		}
	}

	return pattern
}

func dsymEffect(row layout.Row, lane int, command byte, param int) song.ChannelData[volume.Volume] {
	low, high := byte(param), byte(param>>8)
	var cell ultCell
	switch command {
	case 0, 1, 2, 0x20, 0x21, 0x22:
		if low != 0 || command&15 != 0 {
			asylumEffect(row, lane, command&15, low)
		}

		if high != 0 {
			if command < 0x20 {
				high <<= 4
			}

			if !row[lane].HasCommand() {
				setCommand(row, lane, 'D', high)
			} else {
				cell.other, cell.param = 'D', high
			}
		}
	case 3, 4, 5, 6, 7, 12:
		asylumEffect(row, lane, command, low)
	case 9:
		setCommand(row, lane, 'O', byte(param>>1))
		if param >= 0x200 {
			cell.offset = (param >> 1) * 256
		}
	case 0x0a, 0x2a:
		if param < 255 {
			asylumEffect(row, lane, 10, low)
		} else {
			direction := byte(0x10)
			if command == 0x2a {
				direction = 0x20
			}

			asylumEffect(row, lane, 14, direction|high)
			if low&0xf0 != 0 {
				low &= 0xf0
			}

			if low != 0 {
				cell.other, cell.param = 'D', low
			}
		}
	case 0x0b, 0x0f:
		cmd := byte('B')
		if command == 15 {
			cmd = 'A'
		}

		setCommand(row, lane, cmd, byte(min(param, 255)))
	case 0x0d, 0x2b:
		if low > 63 {
			low = 0
		}

		setCommand(row, lane, 'C', low/10*16+low%10)
	case 0x10, 0x13, 0x14, 0x15, 0x17, 0x1f:
		asylumEffect(row, lane, 14, command<<4|low&15)
	case 0x16, 0x19, 0x1c, 0x1d, 0x1e:
		asylumEffect(row, lane, 14, command<<4|byte(min(15, param)))
	case 0x11, 0x12, 0x1a, 0x1b:
		volumeSlide := byte(0xa0) | high
		if command >= 0x1a {
			volumeSlide |= 0x10
		}

		if low == 0 {
			asylumEffect(row, lane, 14, volumeSlide)
		} else {
			pitchSlide := byte(0x10)
			if command == 0x12 || command == 0x1b {
				pitchSlide = 0x20
			}

			asylumEffect(row, lane, 14, pitchSlide|low&15)
			if high != 0 {
				cell.other, cell.param = '@'+channel.MODFineSlideCommand, volumeSlide
			}
		}
	case 0x2f:
		if param != 0 {
			setCommand(row, lane, 'T', byte(min(255, max(1, (param+4)/8))))
		}
	case 0x30:
		pan := byte(param >> 4)
		switch {
		case param&7 != 0:
			pan = [8]byte{0, 0, 43, 86, 128, 170, 212, 255}[param&7]
		case pan < 128:
			pan += 128
		case pan > 128:
			pan = 255 - pan
		default:
			return nil
		}

		setCommand(row, lane, '@'+channel.MODPanCommand, pan)
	case 0x32:
		return dsymRelease{Data: row[lane]}
	}

	if cell.offset != 0 || cell.other != 0 {
		cell.Data = row[lane]
		return cell
	}

	return nil
}
