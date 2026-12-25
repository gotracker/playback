package load

import (
	"bytes"
	"encoding/binary"
	"io"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	composer669Channels = 8
	composer669Rows     = 64
	composer669BPM      = 78
	composer669PCMLimit = 64 << 20
)

func Composer669(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [497]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	signature := string(header[:2])
	count, patterns, restart := header[110], header[111], header[112]
	if signature != "if" && signature != "JN" || count > 64 || patterns == 0 || patterns > 128 || restart >= 128 {
		return nil, errInvalidModule
	}

	var controls int
	for _, char := range header[2:110] {
		if char > 0 && char < 32 {
			controls++
		}
	}

	orders, speeds, breaks := header[113:241], header[241:369], header[369:]
	if end := bytes.IndexByte(orders, 0xff); end >= 0 {
		orders = orders[:end]
	}

	for number, speed := range speeds {
		order := header[113+number]
		if speed > 15 || breaks[number] >= composer669Rows || order >= 128 && order < 0xfe {
			return nil, errInvalidModule
		}
	}

	var initial byte
	for _, order := range orders {
		if order == 0xfe {
			continue
		}

		if order >= patterns || speeds[order] == 0 {
			return nil, errInvalidModule
		}

		if initial == 0 {
			initial = speeds[order]
		}
	}

	if controls > 40 || initial == 0 {
		return nil, errInvalidModule
	}

	headers := make([][25]byte, count)
	budget := uint32(composer669PCMLimit)
	for slot := range headers {
		if _, err := io.ReadFull(reader, headers[slot][:]); err != nil {
			return nil, err
		}

		size := binary.LittleEndian.Uint32(headers[slot][13:])
		if size >= composer669PCMLimit || size > budget {
			return nil, errInvalidModule
		}

		budget -= size
	}

	sequence := make([]song.Pattern, patterns)
	var raw [composer669Rows * composer669Channels * 3]byte
	for number := range sequence {
		if _, err := io.ReadFull(reader, raw[:]); err != nil {
			return nil, err
		}

		sequence[number] = composer669Pattern(raw[:], speeds[number], breaks[number], signature == "JN")
	}

	samples := make([]s3mfile.SCRSFull, count)
	for slot, sample := range headers {
		pcm := make([]byte, binary.LittleEndian.Uint32(sample[13:]))
		if _, err := io.ReadFull(reader, pcm); err != nil {
			return nil, err
		}

		start, end := binary.LittleEndian.Uint32(sample[17:]), binary.LittleEndian.Uint32(sample[21:])
		if start == 0 && end > uint32(len(pcm)) {
			end = 0
		}

		samples[slot] = amfPCM(pcm, sample[:13], 8363, 64, start, min(end, uint32(len(pcm))), false)
	}

	data, err := importedSong(orders, int(initial), composer669BPM, composer669Channels, 0, samples, false, features)
	if err != nil {
		return nil, err
	}

	data.Name = string(bytes.TrimRight(header[2:38], "\x00 "))
	data.Patterns = sequence
	if int(restart) < len(orders) && orders[restart] < patterns {
		data.RestartOrder = index.Order(restart)
	}

	for lane := range data.ChannelSettings {
		data.ChannelSettings[lane].InitialPanning = panning.FromMOD(byte(48 + 160*(lane%2)))
	}

	return data, nil
}

func composer669Pattern(raw []byte, speed, last byte, extended bool) song.Pattern {
	pattern := importedPattern(int(last)+1, composer669Channels)
	var active [composer669Channels]byte
	for number, target := range pattern {
		row := target.(layout.Row)
		for lane := range row {
			pitch, level, effect := raw[0], raw[1], raw[2]
			raw = raw[3:]
			if pitch < 0xfe {
				setNote(row, lane, amfPitch(24+int(pitch>>2)), ((pitch&3)<<4|level>>4)+1)
				active[lane] = 0
			}

			if pitch <= 0xfe {
				setVolume(row, lane, byte((int(level&15)*64+8)/15))
			}

			if effect != 0xff {
				active[lane] = effect
			}

			param := active[lane] & 15
			switch active[lane] >> 4 {
			case 0, 1, 2:
				if param != 0 {
					setCommand(row, lane, "FEG"[active[lane]>>4], param)
				}
			case 3:
				setCommand(row, lane, 'F', 0xf0|param)
				active[lane] = 0
			case 4:
				setCommand(row, lane, 'H', param*17)
			case 5:
				if param != 0 {
					setCommand(row, lane, 'A', param)
					if number == 0 {
						speed = 0
					}
				}

				active[lane] = 0
			case 6:
				if extended && param <= 1 {
					setCommand(row, lane, 'P', []byte{0x4f, 0xf4}[param])
				}
			case 7:
				if extended && pitch < 0xfe {
					setCommand(row, lane, 'Q', param)
				}

				active[lane] = 0
			}
		}

	}

	if speed != 0 {
		stmExtraCommand(&pattern[0], 'A', speed)
	}

	return pattern
}
