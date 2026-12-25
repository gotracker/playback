package load

import (
	"encoding/binary"
	"io"
	"math"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/song"
)

func (module *dtmModule) pattern(raw []byte) (song.Pattern, error) {
	rows := int(binary.BigEndian.Uint16(raw[6:]))
	if module.format == dtm206 {
		rows /= module.speed
	}

	if rows < 1 || rows > 256 {
		return nil, errInvalidModule
	}

	pattern := importedPattern(rows, module.channels)
	if module.format == dtm206 {
		if len(raw) < 12 {
			return nil, io.ErrUnexpectedEOF
		}

		if err := module.tracks(pattern, raw[12:]); err != nil {
			return nil, err
		}

		return pattern, nil
	}

	raw = raw[8:]
	if len(raw) < rows*module.channels*4 {
		return nil, io.ErrUnexpectedEOF
	}

	for _, target := range pattern {
		row := target.(layout.Row)
		for lane := range row {
			event := raw[:4]
			raw = raw[4:]
			pitch, slot := s3mfile.Note(0xff), event[2]>>4
			if module.format == dtm204 {
				if key := event[0]; key > 0 && key < 0x80 {
					pitch = amfPitch(int(key>>4)*12 + int(key&15) - 1)
				}

				if level := event[1] >> 2; level != 0 {
					setVolume(row, lane, level-1)
				}

				slot |= (event[1] & 3) << 4
			} else {
				slot |= event[0] & 0x30
				if period := binary.BigEndian.Uint16(event) & 0xfff; period != 0 && period != 0xfff {
					row[lane].MODPeriod = period
					pitch = amfPitch(48 + int(math.Round(12*math.Log2(428/float64(period)))))
				}
			}

			if slot != 0 || pitch != 0xff {
				setNote(row, lane, pitch, slot)
			}

			command, param := event[2]&15, event[3]
			switch command {
			case 1, 2, 5, 6, 10:
				if param == 0 {
					continue
				}

				if command >= 5 && param >= 0x10 {
					param &= 0xf0
				}
			}

			dtmEffect(row, lane, command, param)
		}
	}

	return pattern, nil
}

func (module *dtmModule) tracks(pattern song.Pattern, raw []byte) error {
	for lane := range module.channels {
		if len(raw) < 2 {
			return io.ErrUnexpectedEOF
		}

		size := int(binary.BigEndian.Uint16(raw))
		padded := size + (size & 1)
		if padded > len(raw)-2 {
			return io.ErrUnexpectedEOF
		}

		track := raw[2 : 2+size]
		raw = raw[2+padded:]
		for tick := 0; len(track) != 0 && tick/module.speed < len(pattern); {
			if len(track) < 6 {
				if len(track) == 1 && track[0] == 0 {
					break
				}

				return io.ErrUnexpectedEOF
			}

			event := track[:6]
			track = track[6:]
			row := pattern[tick/module.speed].(layout.Row)
			dtmTick(row, lane, event, byte(min(tick%module.speed, 15)))
			delay := int(event[5])
			if delay&0x80 != 0 {
				if len(track) == 0 {
					return io.ErrUnexpectedEOF
				}

				delay = (delay&0x7f)<<8 | int(track[0])
				track = track[1:]
			}

			tick += delay
		}
	}

	for number, target := range pattern {
		row := target.(layout.Row)
		for _, cell := range row {
			if cell.HasNote() && cell.Note == 0xfe {
				pattern[number] = dtmRow{Row: row}
				break
			}
		}
	}

	return nil
}

type dtmRow struct {
	layout.Row
}

func (row dtmRow) PlaybackChannel(lane int) song.ChannelData[volume.Volume] {
	cell := row.Row[lane]
	if cell.Note == 0xfe {
		return digiStop{Data: cell}
	}

	return cell
}

func dtmTick(row layout.Row, lane int, event []byte, offset byte) {
	pitch, slot := s3mfile.Note(0xff), row[lane].Instrument
	if row[lane].HasNote() {
		pitch = row[lane].Note
	}

	if event[2] != 0 {
		slot = event[2]
	}

	switch key := event[0]; {
	case key > 0 && key <= 96:
		pitch = amfPitch(int(key))
		if offset != 0 {
			setCommand(row, lane, 'S', 0xd0|offset)
		}
	case key&0x80 != 0:
		if offset != 0 {
			setCommand(row, lane, 'S', 0xc0|offset)
		} else {
			pitch = 0xfe
		}
	}

	if slot != 0 || pitch != 0xff {
		setNote(row, lane, pitch, slot)
	}

	if event[1] != 0 {
		setVolume(row, lane, min(event[1], 64))
	}

	if event[3] != 0 || event[4] != 0 {
		dtmEffect(row, lane, event[3], event[4])
	}
}

func dtmEffect(row layout.Row, lane int, command, param byte) {
	switch command {
	case 8:
		setCommand(row, lane, 'X', byte((int(param)+1)/2))
	case 16:
		setCommand(row, lane, 'V', min(param, 64))
	case 17, 25, 27, 29, 34:
		commands := [...]byte{17: 'W', 25: 'P', 27: 'Q', 29: 'I', 34: 'Y'}
		setCommand(row, lane, commands[command], param)
	case 33:
		if param>>4 == 1 || param>>4 == 2 {
			setCommand(row, lane, 'G'-(param>>4), 0xe0|param&15)
		}
	default:
		dsmEffect(row, lane, command, param)
	}
}
