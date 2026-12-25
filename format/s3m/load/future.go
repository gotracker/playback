package load

import (
	"errors"
	"io"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	futureDefaultSpeed = 3
	futureBPM          = 125
	futureBreak        = 0x49
	futureTrackRows    = 32
	futureMaxTicks     = 1 << 19
	futureMaxRows      = 256
)

func FutureComposer(reader io.Reader, features []feature.Feature) (song.Data, error) {
	module, err := readFutureModule(reader)
	if err != nil {
		return nil, err
	}

	bank, err := module.sampleBank()
	if err != nil {
		return nil, err
	}

	patterns, err := module.expand(bank)
	if err != nil {
		return nil, err
	}

	orders := make([]byte, len(patterns))
	for order := range orders {
		orders[order] = byte(order)
	}

	samples := make([]s3mfile.SCRSFull, len(bank))
	for number, sample := range bank {
		samples[number] = amfPCM(sample.pcm, nil, 8363, 64, uint32(sample.loopStart), uint32(sample.loopEnd), false)
	}

	data, err := importedSong(orders, futureDefaultSpeed, futureBPM, futureChannels, 0, samples, true, features)
	if err != nil {
		return nil, err
	}

	data.Amiga, data.Patterns = true, patterns
	shared := data.ChannelSettings[0].Memory.Shared
	shared.ModCompatibility, shared.ProTracker, shared.AmigaLimits = true, true, true
	settings := *data.MS
	settings.PeriodConverter = data.MODPeriodConverter()
	data.MS = &settings
	data.SampleMix = &song.SampleMix{PreAmp: 0.5}
	for lane, pan := range [futureChannels]byte{64, 192, 192, 64} {
		data.ChannelSettings[lane].InitialPanning = panning.FromMOD(pan)
	}

	return data, nil
}

func (module *futureModule) expand(bank []futureSample) ([]song.Pattern, error) {
	var voices [futureChannels]futureVoice
	var playing [futureChannels]byte
	var patterns []song.Pattern
	var totalTicks, totalRows int
	speed := futureDefaultSpeed
	for offset := 0; offset < len(module.orders); offset += futureOrderSize {
		order := module.orders[offset : offset+futureOrderSize]
		if order[12] != 0 {
			speed = int(order[12])
		}

		var tracks [futureChannels][]byte
		rows := futureTrackRows
		for lane := range tracks {
			start := int(order[lane*3]) * futureBlockSize
			if start >= len(module.patterns) {
				continue
			}

			tracks[lane] = module.patterns[start:]
			for row := range rows {
				if tracks[lane][2*row] == futureBreak {
					rows = max(row, 1)
					break
				}
			}
		}

		totalTicks += rows * speed
		if totalTicks > futureMaxTicks {
			return nil, errors.New("Future Composer: tick limit exceeded")
		}

		var pattern song.Pattern
		for row := range rows {
			var attacks [futureChannels]bool
			for lane, track := range tracks {
				if track == nil {
					continue
				}

				attacks[lane] = voices[lane].beginRow(module, track[row*2:], order[lane*3:], row == 0)
			}

			before := len(pattern)
			ticks := make([][futureChannels]futureTick, speed)
			start := 0
			for tick := range ticks {
				var split bool
				for lane := range voices {
					event := voices[lane].event(module, bank, playing[lane], tick == 0 && attacks[lane])
					ticks[tick][lane] = event
					playing[lane] = event.sample
					split = split || event.change
				}

				if tick != 0 && split {
					pattern = append(pattern, newFutureRow(ticks[start:tick]))
					start = tick
				}
			}

			pattern = append(pattern, newFutureRow(ticks[start:]))
			totalRows += len(pattern) - before
			if totalRows > int(index.NextPattern)*futureMaxRows {
				return nil, errors.New("Future Composer: row limit exceeded")
			}
		}

		patterns = append(patterns, pattern)
	}

	return futurePackPatterns(patterns), nil
}

func futurePackPatterns(patterns []song.Pattern) []song.Pattern {
	var split []song.Pattern
	for _, pattern := range patterns {
		for len(pattern) > futureMaxRows {
			split = append(split, pattern[:futureMaxRows])
			pattern = pattern[futureMaxRows:]
		}

		split = append(split, pattern)
	}

	if len(split) <= int(index.NextPattern) {
		return split
	}

	var packed []song.Pattern
	for _, pattern := range split {
		for _, row := range pattern {
			if len(packed) == 0 || len(packed[len(packed)-1]) == futureMaxRows {
				packed = append(packed, nil)
			}

			last := len(packed) - 1
			packed[last] = append(packed[last], row)
		}
	}

	return packed
}
