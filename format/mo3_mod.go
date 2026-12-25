package format

import (
	"bytes"
	"encoding/binary"
	"fmt"

	"github.com/gotracker/playback/format/mod"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

func (music *mo3Music) mod(features []feature.Feature) (song.Data, error) {
	if len(music.samples) > 31 || len(music.orders) > 128 {
		return nil, errMO3
	}

	data := make([]byte, 1084)
	copy(data[:20], music.name)
	data[950], data[951] = byte(len(music.orders)), byte(music.restart)
	copy(data[952:], music.orders)
	signature := "M.K."
	if music.channels >= 10 {
		signature = fmt.Sprintf("%dCH", music.channels)
	} else if music.channels != 4 {
		signature = fmt.Sprintf("%dCHN", music.channels)
	}

	copy(data[1080:], signature)
	for number := range music.samples {
		sample := &music.samples[number]
		if sample.width() != 1 || sample.channels() != 1 || sample.frames > 131070 {
			return nil, errMO3
		}

		header := data[20+number*30:]
		copy(header[:22], sample.name)
		binary.BigEndian.PutUint16(header[22:], uint16((sample.frames+1)/2))
		header[24], header[25], header[29] = (sample.header[0]-128)>>4, min(sample.header[5], 64), 1
		start := mo3LE.Uint32(sample.header[12:])
		end := min(sample.frames, mo3LE.Uint32(sample.header[16:]))
		if sample.flags&mo3Loop != 0 && start < end {
			binary.BigEndian.PutUint16(header[26:], uint16(start/2))
			binary.BigEndian.PutUint16(header[28:], uint16((end-start)/2))
		}
	}

	for number := range len(music.lengths) / 2 {
		if music.rows(number) > 64 {
			return nil, errMO3
		}

		cells, err := music.pattern(number)
		if err != nil {
			return nil, err
		}

		for _, cell := range cells {
			var pitch uint16
			if cell.mask&mo3Note != 0 && cell.note < 120 {
				periods := [...]uint16{6848, 6464, 6096, 5760, 5424, 5120, 4832, 4560, 4304, 4064, 3840, 3624}
				pitch = min(4094, periods[cell.note%12]>>(cell.note/12))
			}

			if cell.instrument > 31 || cell.effect > 15 {
				return nil, errMO3
			}

			data = append(data, cell.instrument&16|byte(pitch>>8), byte(pitch), cell.instrument<<4|cell.effect, cell.param)
		}

		data = append(data, make([]byte, (64-music.rows(number))*music.channels*4)...)
	}

	for number := range music.samples {
		data = append(data, music.samples[number].pcm...)
		if len(data)&1 != 0 {
			data = append(data, 0)
		}
	}

	loaded, err := mod.MOD.LoadFromReader(bytes.NewReader(data), features)
	if err != nil {
		return nil, err
	}

	result := loaded.(*layout.Song)
	result.InitialTempo, result.InitialBPM = int(music.speed), int(music.tempo)
	for number := range result.Patterns {
		result.Patterns[number] = result.Patterns[number][:music.rows(number)]
	}

	return result, nil
}
