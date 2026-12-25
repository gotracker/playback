package format

import (
	"bytes"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m"
	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

func (music *mo3Music) s3m(features []feature.Feature) (song.Data, error) {
	if music.channels > 32 || len(music.samples) > 255 {
		return nil, errMO3
	}

	const headerSize, sampleSize = 96, 80
	pointers := headerSize + len(music.orders)
	bank := (pointers + 2*len(music.samples) + 15) &^ 15
	data := make([]byte, bank+len(music.samples)*sampleSize)
	copy(data[:28], music.name)
	data[28], data[29] = 0x1a, 16
	mo3LE.PutUint16(data[32:], uint16(len(music.orders)))
	mo3LE.PutUint16(data[34:], uint16(len(music.samples)))
	data[38] = byte(music.flags&0x10 | (music.flags&4)<<4)
	mo3LE.PutUint16(data[40:], 0x1320)
	if len(music.tracker) >= 2 {
		copy(data[40:42], music.tracker)
	}

	data[42] = 1
	copy(data[44:], "SCRM")
	data[48], data[49], data[50] = min(music.header[19], 64), music.speed, music.tempo
	data[51] = 0x80 | min(127, music.preamp())
	copy(data[headerSize:], music.orders)
	for number := range 32 {
		data[64+number] = 0xff
		if number < music.channels {
			data[64+number] = byte(number % 16)
		}
	}

	for number := range music.samples {
		sample := &music.samples[number]
		pos := bank + number*sampleSize
		mo3LE.PutUint16(data[pointers+number*2:], uint16(pos/16))
		header := data[pos : pos+sampleSize]
		copy(header[1:13], sample.filename)
		copy(header[48:76], sample.name)
		header[28] = min(sample.header[5], 64)
		mo3LE.PutUint32(header[32:], sample.frequency(music))
		if sample.flags&mo3Codec == mo3AdLib {
			header[0] = 2
			copy(header[16:28], sample.pcm)
			copy(header[76:], "SCRI")
			continue
		}

		header[0] = 1
		paragraph := len(data) / 16
		header[13] = byte(paragraph >> 16)
		mo3LE.PutUint16(header[14:], uint16(paragraph))
		mo3LE.PutUint32(header[16:], sample.frames)
		copy(header[20:28], sample.header[12:20])
		header[31] = byte((sample.flags&mo3Loop)>>4 | (sample.flags&mo3Stereo)>>9 | (sample.flags&mo3Wide)<<2)
		copy(header[76:], "SCRS")
		data = append(data, sample.pcm...)
		data = append(data, make([]byte, -len(data)&15)...)
	}

	patterns := make([]song.Pattern, len(music.lengths)/2)
	var fmChannels int
	for number := range patterns {
		cells, err := music.pattern(number)
		if err != nil {
			return nil, err
		}

		pattern := make(song.Pattern, music.rows(number))
		for row := range pattern {
			out := make(layout.Row, music.channels)
			for lane := range out {
				cell := cells[row*music.channels+lane]
				if cell.mask == 0 {
					continue
				}

				if slot := int(cell.instrument) - 1; slot >= 0 && slot < len(music.samples) && music.samples[slot].flags&mo3Codec == mo3AdLib && data[64+lane] < 16 {
					data[64+lane] = byte(16 + fmChannels%9)
					fmChannels++
				}

				out[lane] = cell.s3m(lane)
			}

			pattern[row] = out
		}

		patterns[number] = pattern
	}

	loaded, err := s3m.S3M.LoadFromReader(bytes.NewReader(data), features)
	if err != nil {
		return nil, err
	}

	result := loaded.(*layout.Song)
	result.Patterns = patterns
	result.RestartOrder = index.Order(music.restart)
	result.NumChannels = music.channels
	result.ChannelSettings = result.ChannelSettings[:music.channels]
	result.ChannelOrders = make([]index.Channel, music.channels)
	for number := range result.ChannelSettings {
		result.ChannelOrders[number] = index.Channel(number)
		pan := music.header[86+number]
		result.ChannelSettings[number].InitialPanning = panning.FromMOD(pan)
		if pan == 127 {
			result.ChannelSettings[number].InitialPanning = panning.Surround
		}
	}

	return result, nil
}

func (cell mo3Cell) s3m(lane int) channel.Data {
	result := channel.Data{What: s3mfile.PatternFlags(lane), MODChannel: byte(lane), Note: s3mfile.EmptyNote, Volume: volume.Volume(s3mfile.EmptyVolume)}
	if cell.mask&(mo3Note|mo3Instrument) != 0 {
		result.What |= s3mfile.PatternFlagNote
		result.Instrument = cell.instrument
		if cell.mask&mo3Note != 0 {
			result.Note = 0xfe
			if cell.note < 120 {
				result.Note = s3mfile.Note(cell.note/12*16 + cell.note%12)
			}
		}
	}

	if cell.mask&mo3Volume != 0 {
		result.What |= s3mfile.PatternFlagVolume
		result.Volume = volume.Volume(cell.volume)
	}

	if cell.mask&mo3Effect != 0 {
		result.What |= s3mfile.PatternFlagCommand
		result.Command, result.Info = cell.effect, channel.DataEffect(cell.param)
	}

	return result
}
