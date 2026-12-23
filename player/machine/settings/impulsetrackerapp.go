package settings

import (
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/song"
)

type impulseTrackerApp struct {
	defaultApp
	version Player
}

func (app impulseTrackerApp) applyDefaults(user *UserSettings) {
	user.MixProfile = panning.Compatible
	user.ITAllSubsongs = false
	mode, quirks := sampling.Nearest, PlayerIT212
	switch app.version {
	case PlayerIT214, PlayerIT214P3, PlayerIT214P5:
		mode, quirks = sampling.Linear, PlayerIT214
	}

	user.Quirks.Profile.Set(string(quirks))
	user.Resampler = sampling.NewResamplerOverride(mode)
}

func (app impulseTrackerApp) PrepareSong(data song.Data, _ *UserSettings) song.Data {
	if app.version == PlayerIT212 || app.version == PlayerIT214 {
		return data
	}

	beforeSwing := app.version == PlayerIT106 || app.version == PlayerIT200
	beforeTempo := beforeSwing || app.version == PlayerIT204
	return ITReplay{
		IgnoreHighOffset:    app.version == PlayerIT106,
		NoVolumeSwing:       beforeSwing,
		NoTempoSlides:       beforeTempo,
		BasicVolumeColumn:   beforeTempo || app.version == PlayerIT207,
		NoFilterMacros:      app.version != PlayerIT214P3 && app.version != PlayerIT214P5,
		NoInstrumentFilters: app.version != PlayerIT214P5,
		ClassicFilters:      true,
	}.prepare(data)
}
