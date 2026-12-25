package load

import (
	"errors"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

var errInvalidModule = errors.New("invalid tracker module")

func remapPatternOrders[Pattern any](orders []byte, patterns []Pattern) error {
	var referenced [256]bool
	for _, number := range orders {
		if int(number) >= len(patterns) {
			return errInvalidModule
		}

		referenced[number] = true
	}

	for reserved := int(index.NextPattern); reserved < len(referenced); reserved++ {
		if !referenced[reserved] {
			continue
		}

		free := 0
		for free < int(index.NextPattern) && referenced[free] {
			free++
		}

		if free == int(index.NextPattern) {
			return errInvalidModule
		}

		referenced[free] = true
		patterns[free], patterns[reserved] = patterns[reserved], patterns[free]
		for position, number := range orders {
			if int(number) == reserved {
				orders[position] = byte(free)
			}
		}
	}

	return nil
}

func importedSong(orders []byte, speed, bpm, pcmChannels, fmChannels int, samples []s3mfile.SCRSFull, signed bool, features []feature.Feature) (*layout.Song, error) {
	file := s3mfile.File{OrderList: orders, Instruments: samples}
	file.Head.GlobalVolume, file.Head.MixingVolume = 64, 0xc0
	file.Head.InitialSpeed, file.Head.InitialTempo = byte(speed), byte(bpm)
	if signed {
		file.Head.FileFormatInformation = 1
	}

	for number := range file.ChannelSettings {
		switch {
		case number < pcmChannels:
			file.ChannelSettings[number] = s3mfile.ChannelSetting(number % 16)
		case number < pcmChannels+fmChannels:
			file.ChannelSettings[number] = s3mfile.ChannelSetting(16 + (number-pcmChannels)%9)
		default:
			file.ChannelSettings[number] = 0xff
		}
	}

	data, err := convertS3MFileToSong(&file, nil, features, false)
	if err != nil {
		return nil, err
	}

	data.NumChannels = pcmChannels + fmChannels
	for len(data.ChannelSettings) < data.NumChannels {
		data.ChannelSettings = append(data.ChannelSettings, data.ChannelSettings[0])
	}

	data.ChannelSettings = data.ChannelSettings[:data.NumChannels]
	data.ChannelOrders = make([]index.Channel, data.NumChannels)
	for number := range data.ChannelSettings {
		data.ChannelOrders[number] = index.Channel(number)
		setting := &data.ChannelSettings[number]
		setting.InitialPanning = panning.FromMOD(128)
		if number >= pcmChannels {
			setting.OutputChannelNum = number - pcmChannels
		}
	}

	return data, nil
}

func importedPattern(rows, channels int) song.Pattern {
	pattern := make(song.Pattern, rows)
	cells := make(layout.Row, rows*channels)
	for row := range pattern {
		end := (row + 1) * channels
		pattern[row] = cells[row*channels : end : end]
	}

	return pattern
}

func setNote(row layout.Row, number int, pitch s3mfile.Note, instrument byte) {
	cell := &row[number]
	cell.What |= 0x20 | s3mfile.PatternFlags(number&31)
	cell.MODChannel = byte(number)
	cell.Note, cell.Instrument = pitch, instrument
}

func setVolume(row layout.Row, number int, value byte) {
	cell := &row[number]
	cell.What |= 0x40 | s3mfile.PatternFlags(number&31)
	cell.MODChannel = byte(number)
	cell.Volume = volume.Volume(value)
}

func setCommand(row layout.Row, number int, command, param byte) {
	cell := &row[number]
	cell.What |= 0x80 | s3mfile.PatternFlags(number&31)
	cell.MODChannel = byte(number)
	cell.Command, cell.Info = command-'@', channel.DataEffect(param)
}
