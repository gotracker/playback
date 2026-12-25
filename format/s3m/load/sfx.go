package load

import (
	"encoding/binary"
	"io"
	"slices"

	modfile "github.com/gotracker/goaudiofile/music/tracked/mod"
	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	s3mPeriod "github.com/gotracker/playback/format/s3m/period"
	"github.com/gotracker/playback/format/s3m/settings"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	sfxChannels = 4
	sfxRows     = 64
	sfxSpeed    = 6
	sfxV1Slots  = 15
	sfxV2Slots  = 31
)

func SoundFX(reader io.Reader, features []feature.Feature) (song.Data, error) {
	sizes, bpm, err := sfxHeader(reader)
	if err != nil {
		return nil, err
	}

	headers := make([]modfile.InstrumentHeader, len(sizes))
	if err := binary.Read(reader, binary.LittleEndian, headers); err != nil {
		return nil, err
	}

	var invalid int
	for idx := range headers {
		sample := &headers[idx]
		sample.Volume = min(sample.Volume, 64)
		for pos, value := range sample.Name {
			if value != 0 && value < ' ' {
				sample.Name[pos] = ' '
				invalid++
			}
		}
	}

	if invalid >= 128 {
		return nil, errInvalidModule
	}

	var sequence [2 + 128]byte
	if _, err := io.ReadFull(reader, sequence[:]); err != nil {
		return nil, err
	}

	length, restart := sequence[0], sequence[1]
	if length == 0 || length > 128 {
		return nil, errInvalidModule
	}

	orders := sequence[2 : 2+length]
	last := slices.Max(orders)
	if last >= byte(index.NextPattern) {
		return nil, errInvalidModule
	}

	if len(sizes) == sfxV2Slots {
		var extra [4]byte
		if _, err := io.ReadFull(reader, extra[:]); err != nil {
			return nil, err
		}
	}

	patterns := make([][sfxRows][sfxChannels]modfile.Channel, int(last)+1)
	if err := binary.Read(reader, binary.BigEndian, patterns); err != nil {
		return nil, err
	}

	samples, err := sfxSamples(reader, sizes, headers)
	if err != nil {
		return nil, err
	}

	data, err := importedSong(orders, sfxSpeed, bpm, sfxChannels, 0, samples, true, features)
	if err != nil {
		return nil, err
	}

	data.InitialBPM, data.Amiga = bpm, true
	if restart < length {
		data.RestartOrder = index.Order(restart)
	}

	data.MS = settings.GetMachineSettings(true)
	shared := data.ChannelSettings[0].Memory.Shared
	shared.ModCompatibility, shared.AmigaLimits = true, true
	for lane := range data.ChannelSettings {
		pan := s3mfile.DefaultPanningLeft
		if lane == 1 || lane == 2 {
			pan = s3mfile.DefaultPanningRight
		}

		data.ChannelSettings[lane].InitialPanning = panning.Panning(pan.Value())
	}

	converter := data.MODPeriodConverter()
	var periods [sfxEndNote]uint16
	for key := sfxFirstNote; key < len(periods); key++ {
		periods[key] = uint16(converter.GetPeriod(note.Normal(key)) / 4)
	}

	first := dsmText(headers[0].Name[:])
	breakIsCut := first == "BASSE2.AMI" || first == "PRA1.AMI"
	var slides [sfxChannels]sfxSlide
	data.Patterns = make([]song.Pattern, len(orders))
	for order, number := range orders {
		pattern := importedPattern(sfxRows, sfxChannels)
		for rowNum, cells := range patterns[number] {
			row := pattern[rowNum].(layout.Row)
			var endPattern bool
			for lane, cell := range cells {
				if err := slides[lane].decode(row, lane, cell, headers, periods[:], breakIsCut); err != nil {
					return nil, err
				}

				endPattern = endPattern || row[lane].Command == 'C'-'@'
			}

			if endPattern {
				break
			}
		}

		data.OrderList[order] = index.Pattern(order)
		data.Patterns[order] = pattern
	}

	return data, nil
}

func sfxHeader(reader io.Reader) ([]uint32, int, error) {
	const (
		v1Offset = 4 * sfxV1Slots
		v2Offset = 4 * sfxV2Slots
		maxBytes = 131072
		clock    = 14565 * 122
	)

	var raw [v2Offset + 20]byte
	if _, err := io.ReadFull(reader, raw[:v1Offset+20]); err != nil {
		return nil, 0, err
	}

	offset := v1Offset
	if string(raw[offset:offset+4]) != "SONG" {
		if _, err := io.ReadFull(reader, raw[v1Offset+20:]); err != nil {
			return nil, 0, err
		}

		offset = v2Offset
		if string(raw[offset:offset+4]) != "SO31" {
			return nil, 0, errInvalidModule
		}
	}

	divider := int(binary.BigEndian.Uint16(raw[offset+4:]))
	if divider < 178 {
		return nil, 0, errInvalidModule
	}

	sizes := make([]uint32, offset/4)
	for idx := range sizes {
		sizes[idx] = binary.BigEndian.Uint32(raw[idx*4:])
		if sizes[idx] > maxBytes {
			return nil, 0, errInvalidModule
		}
	}

	return sizes, (clock + divider/2) / divider, nil
}

func sfxSamples(reader io.Reader, sizes []uint32, headers []modfile.InstrumentHeader) ([]s3mfile.SCRSFull, error) {
	samples := make([]s3mfile.SCRSFull, len(sizes))
	for idx, size := range sizes {
		sample := headers[idx]
		frames := uint32(sample.Len.Value())
		start := uint32(sample.LoopStart.Value() / 2)
		span := uint32(sample.LoopEnd.Value())
		if span > 2 {
			frames = size
		}

		end := min(start+span, frames)
		if end < start+4 {
			start, end = 0, 0
		}

		if frames > size {
			return nil, errInvalidModule
		}

		raw := make([]byte, size)
		if _, err := io.ReadFull(reader, raw); err != nil {
			return nil, err
		}

		rate := s3mPeriod.CalcFinetuneC4SampleRate(sample.FineTune&15 ^ 8)
		samples[idx] = amfPCM(raw[:frames:frames], []byte(dsmText(sample.Name[:])), uint32(rate), sample.Volume, start, end, false)
	}

	return samples, nil
}
