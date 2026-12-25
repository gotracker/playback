package load

import (
	"io"

	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const pumaDefaultSpeed = 6

func Puma(reader io.Reader, features []feature.Feature) (song.Data, error) {
	module, err := readPumaModule(reader)
	if err != nil {
		return nil, err
	}

	patterns, err := module.expand()
	if err != nil {
		return nil, err
	}

	orders := make([]byte, len(patterns))
	for number := range orders {
		orders[number] = byte(number)
	}

	data, err := importedSong(orders, pumaDefaultSpeed, 125, packedMODChannels, 0, module.samples, true, features)
	if err != nil {
		return nil, err
	}

	data.Name, data.Patterns, data.Amiga = module.name, patterns, true
	shared := data.ChannelSettings[0].Memory.Shared
	shared.ModCompatibility, shared.ProTracker, shared.AmigaLimits = true, true, true
	settings := *data.MS
	settings.PeriodConverter = data.MODPeriodConverter()
	data.MS = &settings
	for lane, pan := range [...]byte{64, 192, 192, 64} {
		data.ChannelSettings[lane].InitialPanning = panning.FromMOD(pan)
	}

	return data, nil
}

func (module *pumaModule) expand() ([]song.Pattern, error) {
	var voices [packedMODChannels]pumaVoice
	var playing [packedMODChannels]byte
	var totalRows int
	patterns := make([]song.Pattern, len(module.orders)/pumaOrderSize)
	speed := pumaDefaultSpeed
	for number := range patterns {
		entry := module.orders[number*pumaOrderSize:]
		if entry[12] != 0 {
			speed = int(entry[12])
		}

		pattern := make(song.Pattern, 0, pumaTrackRows)
		for row := range pumaTrackRows {
			var attacks [packedMODChannels]bool
			var effects [packedMODChannels]uint16
			for lane := range voices {
				track := entry[lane*3:]
				var event [3]byte
				if int(track[0]) < len(module.tracks) {
					event = module.tracks[track[0]][row]
				}

				voice := &voices[lane]
				if row == 0 {
					voice.porta, voice.slide = 0, 0
				}

				attacks[lane] = event[0] != 0
				effects[lane] = voice.begin(module, track, event)
			}

			ticks := make([][packedMODChannels]futureTick, speed)
			start := 0
			for tick := range ticks {
				var split bool
				for lane := range voices {
					event := voices[lane].next(playing[lane], tick == 0 && attacks[lane])
					ticks[tick][lane] = event
					playing[lane] = event.sample
					split = split || event.change
				}

				if tick != 0 && split {
					pattern = append(pattern, pumaRow(ticks[start:tick], effects))
					start = tick
					clear(effects[:])
				}
			}

			pattern = append(pattern, pumaRow(ticks[start:], effects))
		}

		totalRows += len(pattern)
		if totalRows > int(index.NextPattern)*futureMaxRows {
			return nil, errInvalidModule
		}

		patterns[number] = pattern
	}

	return futurePackPatterns(patterns), nil
}

func pumaRow(ticks [][packedMODChannels]futureTick, effects [packedMODChannels]uint16) futureRow {
	row := newFutureRow(ticks)
	for lane, effect := range effects {
		cell := &row.Row[lane]
		if cell.HasNote() && ticks[0][lane].sample != 0 {
			cell.MODPeriod = uint16(ticks[0][lane].pitch / 4)
		}

		if effect>>8 == 0xc {
			cell.MODEffect = effect
		} else if effect != 0 {
			asylumEffect(row.Row, lane, byte(effect>>8), byte(effect))
		}
	}

	return row
}
