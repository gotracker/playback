package load

import (
	"encoding/binary"
	"io"
	"math"
	"slices"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

func DynamicStudio(reader io.Reader, features []feature.Feature) (song.Data, error) {
	const (
		trackNameSize = 8
		sampleSize    = 32
		cellSize      = 4
	)
	var header [64]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	channels, count, length := int(header[45]), int(header[46]), int(header[47])
	if string(header[:5]) != "DSm\x1a\x20" || channels < 1 || channels > 16 || count == 0 || length == 0 || header[49] > 100 {
		return nil, errInvalidModule
	}

	input, err := dsmRead(reader)
	if err != nil {
		return nil, err
	}

	if len(input) < channels+length {
		return nil, io.ErrUnexpectedEOF
	}

	orders := input[channels : channels+length]
	patternCount := int(slices.Max(orders)) + 1
	if patternCount > int(index.NextPattern) {
		return nil, errInvalidModule
	}

	tracks := patternCount * channels
	bank := channels + length + tracks*trackNameSize
	patterns := bank + count*sampleSize
	pcm := patterns + tracks*dsmRows*cellSize
	if len(input) < pcm {
		return nil, io.ErrUnexpectedEOF
	}

	samples := make([]s3mfile.SCRSFull, count)
	for slot := range samples {
		info := input[bank+slot*sampleSize:]
		word := binary.LittleEndian.Uint16
		frames := uint32(word(info[23:]))
		start, span := uint32(word(info[27:])), uint32(word(info[29:]))
		flags := uint16(dsmSigned)
		if span > 2 {
			flags |= dsmLoop
		}

		if info[22] == 16 {
			flags |= dsmWide
		}

		fine := int8(info[25]<<4) >> 4
		rate := uint32(math.Round(8363 * math.Exp2(float64(fine)/96)))
		sample, err := dsmPCM(input[pcm:], info[:22], frames, start, start+span, rate, info[26], flags)
		if err != nil {
			return nil, err
		}

		samples[slot] = sample
		pcm += len(sample.Sample)
	}

	data, err := importedSong(orders, 6, 125, channels, 0, samples, true, features)
	if err != nil {
		return nil, err
	}

	data.Name = dsmText(header[5:25])
	data.GlobalVolume = volume.Volume((int(header[49])*64 + 50) / 100)
	for number := range channels {
		data.ChannelSettings[number].InitialPanning = panning.FromMOD((input[number] & 15) * 17)
	}

	data.Patterns = make([]song.Pattern, patternCount)
	for number := range data.Patterns {
		pattern := importedPattern(dsmRows, channels)
		for _, row := range pattern {
			cells := row.(layout.Row)
			for lane := range cells {
				event := input[patterns : patterns+cellSize]
				patterns += cellSize
				pitch := s3mfile.Note(s3mfile.EmptyNote)
				if note := event[1]; note != 0 && note <= 168 {
					pitch = dsmPitch(note/2 + 23)
				}

				if event[0] != 0 || pitch != s3mfile.EmptyNote {
					setNote(cells, lane, pitch, event[0])
				}

				dynamicEffect(cells, lane, event[2], event[3])
			}
		}

		data.Patterns[number] = pattern
	}

	return data, nil
}

func dynamicEffect(row layout.Row, number int, effect, param byte) {
	switch {
	case effect == 8:
		switch param >> 4 {
		case 0:
			setCommand(row, number, 'S', 0x80|param)
		case 1:
			setCommand(row, number, 'D', param<<4)
		case 2:
			dsmEffect(row, number, 14, param|0xa0)
		case 3, 4:
			dsmEffect(row, number, 14, param-0x20)
		}
	case effect == 0x13:
		pan := param & 0x3f
		switch param >> 6 {
		case 0:
			pan += 64
		case 1:
			pan = 128 - pan
		case 2:
			pan = 64 - pan
		}

		setCommand(row, number, 'X', pan)
	case effect>>4 == 2:
		setVolume(row, number, (effect&15)*4+4)
		setCommand(row, number, 'O', param)
	case effect <= 15 || effect == 0x11 || effect == 0x12:
		dsmEffect(row, number, effect&15, param)
	}
}
