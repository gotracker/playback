package load

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	ftmChannels   = 8
	ftmSampleRate = 8287
	ftmClock      = 1777517.482
	ftmMinTimer   = 0x1000
	ftmMaxTimer   = 0x4fff
	ftmMaxLoops   = 16
)

func FTM(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [82]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	word := binary.BigEndian.Uint16
	count, measures, timer := header[5], int(word(header[6:])), word(header[8:])
	speed, rows := int(header[14]), int(header[15])
	if string(header[:5]) != "FTMN\x03" || count > 63 || measures == 0 || measures > int(index.NextPattern) || timer < ftmMinTimer || timer > ftmMaxTimer || header[10] >= 12 || header[12] > 63 || header[13]&0xfd != 1 || speed < 1 || speed > 24 || rows != 96/speed || header[80] > 64 || header[81] != 0 {
		return nil, errInvalidModule
	}

	names := make([][32]byte, count)
	for slot := range names {
		if _, err := io.ReadFull(reader, names[slot][:]); err != nil {
			return nil, err
		}
	}

	var effects [64][]byte
	for range header[80] {
		var prefix [4]byte
		if _, err := io.ReadFull(reader, prefix[:]); err != nil {
			return nil, err
		}

		lines, slot := word(prefix[:]), word(prefix[2:])
		if lines > 512 || slot >= 64 || effects[slot] != nil {
			return nil, errInvalidModule
		}

		effects[slot] = make([]byte, 4*lines)
		if _, err := io.ReadFull(reader, effects[slot]); err != nil {
			return nil, err
		}
	}

	tracks := make([][ftmChannels]uint16, measures*rows)
	for lane := range ftmChannels {
		var prefix [6]byte
		if _, err := io.ReadFull(reader, prefix[:]); err != nil {
			return nil, err
		}

		defaultGap, size := int(word(prefix[:])), binary.BigEndian.Uint32(prefix[2:])
		if size%2 != 0 || size > uint32(len(tracks))*4 {
			return nil, errInvalidModule
		}

		raw := make([]byte, size)
		if _, err := io.ReadFull(reader, raw); err != nil {
			return nil, err
		}

		line, gap := 0, defaultGap
		for len(raw) > 0 {
			cell := word(raw)
			raw = raw[2:]
			if cell>>12 == 15 {
				gap = int(cell & 0xfff)
				continue
			}

			line += gap
			if line >= len(tracks) {
				return nil, errInvalidModule
			}

			tracks[line][lane] = cell
			line++
			gap = defaultGap
		}
	}

	orders, err := ftmOrders(tracks, rows)
	if err != nil {
		return nil, err
	}

	samples := make([]s3mfile.SCRSFull, count)
	for slot, name := range names {
		var pcm []byte
		var start, end uint32
		if name[0] != 0 {
			var lengths [4]byte
			if _, err := io.ReadFull(reader, lengths[:]); err != nil {
				return nil, err
			}

			start = 2 * uint32(word(lengths[:]))
			end = start + 2*uint32(word(lengths[2:]))
			pcm = make([]byte, end)
			if _, err := io.ReadFull(reader, pcm); err != nil {
				return nil, err
			}
		}

		samples[slot] = amfPCM(pcm, name[:30], ftmSampleRate, 64, start, end, false)
	}

	bpm := ftmClock / float64(timer)
	data, err := importedSong(orders, speed, min(255, int(bpm)), ftmChannels, 0, samples, true, features)
	if err != nil {
		return nil, err
	}

	title, _, _ := bytes.Cut(header[16:48], []byte{0})
	data.Name, data.Amiga = string(title), true
	data.InitialBPM = int(bpm)
	data.Timing.Fraction = int(math.Round((bpm - float64(int(bpm))) * song.TempoPrecision))
	data.GlobalVolume = volume.Volume((int(header[12])*64 + 31) / 63)
	for lane, pan := range [ftmChannels]byte{64, 64, 192, 192, 192, 192, 64, 64} {
		data.ChannelSettings[lane].InitialPanning = panning.FromMOD(pan)
		data.ChannelSettings[lane].Muted = header[11]&(1<<lane) == 0
	}

	data.Patterns = make([]song.Pattern, measures)
	for measure := range data.Patterns {
		pattern := importedPattern(rows, ftmChannels)
		for number, target := range pattern {
			row := target.(layout.Row)
			for lane, cell := range tracks[measure*rows+number] {
				code, param, key := cell>>12, byte(cell>>6)&63, int(cell&63)
				if code <= 10 {
					row[lane].Instrument = param
					if code > 0 {
						setVolume(row, lane, byte(((code-1)*64+4)/9))
					}
				}

				if key >= 35 {
					setNote(row, lane, 0xfe, 0)
				} else if key != 0 && code != 12 {
					setNote(row, lane, amfPitch(35+key), row[lane].Instrument)
				}
			}
		}

		data.Patterns[measure] = pattern
	}

	if err := ftmSchedule(data.Patterns, tracks, orders, effects, speed, header[11]); err != nil {
		return nil, err
	}

	return data, nil
}

func ftmOrders(tracks [][ftmChannels]uint16, rows int) ([]byte, error) {
	const maxOrders = 255
	var stack [ftmMaxLoops]struct{ start, count int }
	var depth int
	var orders []byte
	for line, track := range tracks {
		if line%rows == 0 {
			if len(orders) == maxOrders {
				return nil, errInvalidModule
			}

			orders = append(orders, byte(line/rows))
		}

		for _, cell := range track {
			if cell>>12 != 14 {
				continue
			}

			if count := int(cell>>6) & 63; count > 0 {
				if depth == len(stack) {
					return nil, errInvalidModule
				}

				stack[depth].start, stack[depth].count = len(orders)-1, count
				depth++
			} else if depth > 0 {
				depth--
				loop := stack[depth]
				section := orders[loop.start:]
				if len(section)*(loop.count-1) > maxOrders-len(orders) {
					return nil, errInvalidModule
				}

				for repeat := 1; repeat < loop.count; repeat++ {
					orders = append(orders, section...)
				}
			}
		}
	}

	return orders, nil
}
