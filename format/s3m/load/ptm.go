package load

import (
	"bytes"
	"encoding/binary"
	"io"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice/loop"
)

const (
	ptmHeaderSize = 608
	ptmSampleSize = 80
	ptmWide       = 0x10
)

func PTM(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [ptmHeaderSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	word := binary.LittleEndian.Uint16
	if string(header[44:48]) != "PTMF" || header[28] != 0x1a || header[30] > 2 || word(header[40:]) != 0 {
		return nil, errInvalidModule
	}

	length, slots := int(word(header[32:])), int(word(header[34:]))
	count, channels := int(word(header[36:])), int(word(header[38:]))
	if length == 0 || length > 256 || slots == 0 || slots > 255 || count == 0 || count > 128 || channels == 0 || channels > 32 {
		return nil, errInvalidModule
	}

	orders := header[96 : 96+length]
	for _, order := range orders {
		if order < byte(index.NextPattern) && int(order) >= count {
			return nil, errInvalidModule
		}
	}

	body, err := amfBody(reader)
	if err != nil {
		return nil, err
	}

	if len(body) < slots*ptmSampleSize {
		return nil, io.ErrUnexpectedEOF
	}

	samples := make([]s3mfile.SCRSFull, slots)
	budget := uint32(amfMaxBytes)
	var pingPong, wide [256]bool
	var sampleRanges [][2]int
	for slot := range samples {
		info := body[slot*ptmSampleSize:][:ptmSampleSize]
		flags := info[0]
		rate := uint32(word(info[14:])) * 2
		var raw []byte
		var start, end uint32
		if flags&3 == 1 {
			long := binary.LittleEndian.Uint32
			position, size := long(info[18:]), long(info[22:])
			wide[slot+1] = flags&ptmWide != 0
			if size > 0 {
				if position < uint32(ptmHeaderSize+slots*ptmSampleSize) || size > budget || uint64(position)+uint64(size) > uint64(ptmHeaderSize+len(body)) || wide[slot+1] && size%2 != 0 {
					return nil, errInvalidModule
				}

				position -= ptmHeaderSize
				sampleRanges = append(sampleRanges, [2]int{int(position), int(position + size)})
				budget -= size
				raw = bytes.Clone(body[position : position+size])
				for offset := 1; offset < len(raw); offset++ {
					raw[offset] += raw[offset-1]
				}
			}

			if flags&4 != 0 {
				start, end = long(info[26:]), long(info[30:])
				if end > start {
					end--
				}

				if wide[slot+1] {
					start /= 2
					end /= 2
				}

				pingPong[slot] = flags&8 != 0
			}
		}

		samples[slot] = amfPCM(raw, info[48:76], rate, info[13], start, end, wide[slot+1])
		copy(samples[slot].Head.Filename[:], info[1:13])
	}

	positions := make([]int, count)
	for number := range positions {
		segment := int(word(header[352+number*2:]))
		if segment != 0 {
			position := segment*16 - ptmHeaderSize
			if position < slots*ptmSampleSize || position >= len(body) {
				return nil, errInvalidModule
			}

			positions[number] = position
		}
	}

	patterns := make([]song.Pattern, count)
	decoded := make(map[int]song.Pattern)
	for number, position := range positions {
		if position == 0 {
			patterns[number] = importedPattern(64, channels)
			continue
		}

		if pattern := decoded[position]; pattern != nil {
			patterns[number] = pattern
			continue
		}

		end := len(body)
		for _, next := range positions {
			if next > position {
				end = min(end, next)
			}
		}

		for _, span := range sampleRanges {
			if position >= span[0] && position < span[1] {
				return nil, errInvalidModule
			}

			if span[0] > position {
				end = min(end, span[0])
			}
		}

		patterns[number], err = ptmPattern(body[position:end], channels, &wide)
		if err != nil {
			return nil, err
		}

		decoded[position] = patterns[number]
	}

	data, err := importedSong(orders, 6, 125, channels, 0, samples, true, features)
	if err != nil {
		return nil, err
	}

	data.Name, data.Patterns = dsmText(header[:28]), patterns
	for lane := range data.ChannelSettings {
		data.ChannelSettings[lane].InitialPanning = panning.FromMOD((header[64+lane]&15)*16 + 4)
	}

	for slot := range samples {
		if pingPong[slot] {
			ptmPingPong(data, slot)
		}
	}

	return data, nil
}

func ptmPingPong(data *layout.Song, slot int) {
	pcm := data.Instruments[slot].Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
	if repeat, ok := pcm.SustainLoop.(*loop.Normal); ok {
		pcm.SustainLoop = &loop.PingPong{Settings: repeat.Settings}
	}
}

func ptmPattern(raw []byte, channels int, wide *[256]bool) (song.Pattern, error) {
	pattern := importedPattern(64, channels)
	buf := bytes.NewBuffer(raw)
	var instruments [32]byte
	for number, target := range pattern {
		row := target.(layout.Row)
		for {
			flags, err := buf.ReadByte()
			if err != nil {
				return nil, io.ErrUnexpectedEOF
			}

			if flags == 0 {
				break
			}

			lane := int(flags & 31)
			if flags&0x20 != 0 {
				pair := buf.Next(2)
				if len(pair) < 2 {
					return nil, io.ErrUnexpectedEOF
				}

				if lane < channels {
					pitch := amfPitch(int(pair[0]) - 13)
					if pair[0] == 254 {
						pitch = 0xfe
					}

					setNote(row, lane, pitch, pair[1])
					if pair[1] != 0 {
						instruments[lane] = pair[1]
					}
				}
			}

			if flags&0x40 != 0 {
				pair := buf.Next(2)
				if len(pair) < 2 {
					return nil, io.ErrUnexpectedEOF
				}

				if lane < channels {
					ptmEffect(row, lane, pair[0], pair[1])
				}
			}

			if flags&0x80 != 0 {
				level, err := buf.ReadByte()
				if err != nil {
					return nil, io.ErrUnexpectedEOF
				}

				if lane < channels {
					setVolume(row, lane, min(level, 64))
				}
			}
		}

		for lane, cell := range row {
			if cell.Command != 'O'-'@' || !wide[instruments[lane]] {
				continue
			}

			row[lane].Info /= 2
			if cell.Info&1 != 0 {
				exact := ultCell{Data: row[lane], offset: int(cell.Info) * 128}
				exact.store(pattern, number, lane)
			}
		}
	}

	return pattern, nil
}

func ptmEffect(row layout.Row, lane int, effect, param byte) {
	switch effect {
	case 8:
		setCommand(row, lane, 'S', 0x80|(max(param>>3, 1)-1)&15)
	case 0x10:
		setCommand(row, lane, 'V', min(param, 64))
	case 0x11:
		setCommand(row, lane, 'Q', param)
	case 0x12:
		setCommand(row, lane, 'U', param)
	default:
		dsmEffect(row, lane, effect, param)
	}
}
