package settings

import (
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/song"
)

type proTrackerApp struct {
	defaultApp
	cia bool
}

func (proTrackerApp) applyDefaults(user *UserSettings) {
	user.RawMODPeriods = true
}

func (app proTrackerApp) NewPlayback(data song.Data, user *UserSettings) Playback {
	if user.MixProfile == panning.CompatibleFT2 {
		user.MixProfile = panning.Compatible
	}

	var fallback *sampling.Resampler
	if !isMODSong(data) {
		fallback = sampling.NewResampler(sampling.Nearest)
	}

	playback := app.newPlayback(data, user, data.GetNumChannels(), fallback)
	playback.ChannelPan = func(channel int) panning.Position {
		switch channel % 4 {
		case 1, 2:
			return panning.MakeStereoPosition(1, 0, 1)
		default:
			return panning.MakeStereoPosition(0, 0, 1)
		}
	}

	if app.cia {
		var remainder int64
		playback.TickSamples = func(rate, bpm int) int {
			if bpm <= 0 {
				return 0
			}

			const palClock = 709379
			cycles := 1773447/bpm + 1
			total := int64(rate)*int64(cycles) + remainder
			remainder = total % palClock
			return int(total / palClock)
		}
	}

	return playback
}
