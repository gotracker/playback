package settings

import (
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/song"
)

type fastTrackerApp struct {
	defaultApp
	version Player
}

func (fastTrackerApp) applyDefaults(user *UserSettings) {
	user.Quirks.Profile.Set(string(PlayerFT210))
	user.MixProfile = panning.CompatibleFT2
}

func (app fastTrackerApp) NewPlayback(data song.Data, user *UserSettings) Playback {
	playback := app.defaultApp.NewPlayback(data, user)
	if app.version == PlayerFT210 {
		return playback
	}
	playback.InstantVolume = app.version == PlayerFT206
	var remainder, divisor int64
	playback.TickSamples = func(rate, bpm int) int {
		if bpm <= 0 {
			return 0
		}

		next := 2 * int64(bpm)
		if divisor != 0 && divisor != next {
			remainder = remainder * next / divisor
		}

		divisor = next
		total := int64(rate)*5 + remainder
		remainder = total % divisor
		return int(total / divisor)
	}

	return playback
}
