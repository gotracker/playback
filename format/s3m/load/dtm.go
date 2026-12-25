package load

import (
	"encoding/binary"
	"io"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	dtmPT  = "\x00\x00\x00\x00"
	dtm204 = "2.04"
	dtm206 = "2.06"
)

type dtmModule struct {
	sequence, properties, instruments, settings []byte
	patterns                                    [256][]byte
	samples                                     [255][]byte
	format                                      string
	speed, channels                             int
}

func DTM(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [22]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	word, long := binary.BigEndian.Uint16, binary.BigEndian.Uint32
	size := long(header[4:])
	if string(header[:4]) != "D.T." || size < 14 || size > 256 || word(header[8:]) != 0 {
		return nil, errInvalidModule
	}

	body, err := amfBody(reader)
	if err != nil {
		return nil, err
	}

	if len(body) < int(size)-14 {
		return nil, io.ErrUnexpectedEOF
	}

	module := dtmModule{speed: int(word(header[14:]))}
	if module.speed == 0 {
		module.speed = 6
	}

	bpm := int(word(header[16:]))
	if bpm == 0 {
		bpm = 125
	}

	if module.speed > 255 || bpm > song.MaxExtendedBPM {
		return nil, errInvalidModule
	}

	if err := module.chunks(body[size-14:]); err != nil {
		return nil, err
	}

	orders := module.sequence
	length, restart := int(word(orders)), int(word(orders[2:]))
	if length == 0 || length > 256 || length > len(orders)-8 {
		return nil, errInvalidModule
	}

	orders = orders[8 : 8+length]
	count := int(word(module.properties[2:]))
	if count > len(module.patterns) {
		return nil, errInvalidModule
	}

	for number, pattern := range module.patterns {
		if pattern != nil {
			count = max(count, number+1)
		}
	}

	var referenced [256]bool
	for _, number := range orders {
		if module.patterns[number] == nil {
			return nil, errInvalidModule
		}

		referenced[number] = true
	}

	for reserved := int(index.NextPattern); reserved < len(module.patterns); reserved++ {
		if !referenced[reserved] {
			continue
		}

		free := 0
		for free < int(index.NextPattern) && referenced[free] {
			free++
		}

		if free == int(index.NextPattern) {
			return nil, errInvalidModule
		}

		referenced[free] = true
		module.patterns[free], module.patterns[reserved] = module.patterns[reserved], module.patterns[free]
		for position, number := range orders {
			if int(number) == reserved {
				orders[position] = byte(free)
			}
		}
	}

	data, err := importedSong(orders, module.speed, bpm, module.channels, 0, nil, true, features)
	if err != nil {
		return nil, err
	}

	data.Name, data.InitialBPM = dsmText(body[:size-14]), bpm
	if restart < length {
		data.RestartOrder = index.Order(restart)
	}

	if err := module.globals(data, header[10] == 0); err != nil {
		return nil, err
	}

	if err := module.bank(data, long(header[18:]), features); err != nil {
		return nil, err
	}

	data.Patterns = make([]song.Pattern, count)
	for number, raw := range module.patterns {
		if raw == nil {
			continue
		}

		data.Patterns[number], err = module.pattern(raw)
		if err != nil {
			return nil, err
		}
	}

	return data, nil
}

func (module *dtmModule) chunks(body []byte) error {
	word := binary.BigEndian.Uint16
	for len(body) > 0 {
		if len(body) < 8 {
			return io.ErrUnexpectedEOF
		}

		tag, size := string(body[:4]), binary.BigEndian.Uint32(body[4:])
		if size > uint32(len(body)-8) {
			return io.ErrUnexpectedEOF
		}

		chunk := body[8 : 8+size : 8+size]
		body = body[8+size:]
		var target *[]byte
		switch tag {
		case "PATT":
			target = &module.properties
		case "S.Q.":
			target = &module.sequence
		case "INST":
			target = &module.instruments
		case "SV19":
			target = &module.settings
		case "DAPT":
			if len(chunk) < 8 || int(word(chunk[4:])) >= len(module.patterns) {
				return errInvalidModule
			}

			target = &module.patterns[word(chunk[4:])]
		case "DAIT":
			if len(chunk) < 2 || int(word(chunk)) >= len(module.samples) {
				return errInvalidModule
			}

			target = &module.samples[word(chunk)]
			chunk = chunk[2:]
		default:
			continue
		}

		if *target != nil {
			return errInvalidModule
		}

		*target = chunk
	}

	if len(module.properties) < 8 || len(module.sequence) < 8 {
		return errInvalidModule
	}

	module.channels = int(word(module.properties))
	module.format = string(module.properties[4:8])
	if module.channels < 1 || module.channels > 32 || module.format != dtmPT && module.format != dtm204 && module.format != dtm206 {
		return errInvalidModule
	}

	return nil
}

func (module *dtmModule) globals(data *layout.Song, oldStereo bool) error {
	if oldStereo {
		for lane := range data.ChannelSettings {
			pan := [...]byte{64, 192, 192, 64}
			data.ChannelSettings[lane].InitialPanning = panning.FromMOD(pan[lane%4])
		}
	}

	settings := module.settings
	if settings == nil {
		return nil
	}

	if len(settings) < 70 {
		return io.ErrUnexpectedEOF
	}

	fraction := binary.BigEndian.Uint32(settings[2:])
	data.Timing.Fraction = int((uint64(fraction)*song.TempoPrecision + 1<<31) >> 32)
	if data.Timing.Fraction == song.TempoPrecision {
		data.InitialBPM++
		data.Timing.Fraction = 0
	}

	word := binary.BigEndian.Uint16
	for lane := range data.ChannelSettings {
		pan := min(int(word(settings[6+lane*2:])), 180)
		data.ChannelSettings[lane].InitialPanning = panning.FromMOD(byte(min(255, (pan*256+90)/180)))
	}

	if len(settings) >= 88 {
		data.GlobalVolume = volume.Volume(min(word(settings[86:]), 256) / 4)
	}

	if len(settings) >= 280 {
		for lane := range data.ChannelSettings {
			data.ChannelSettings[lane].InitialVolume = volume.Volume(min(word(settings[216+lane*2:]), 128) / 2)
		}

		data.SampleMix.PreAmp *= 2
	}

	return nil
}
