package settings

import (
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/song"
)

type desktopApp struct {
	defaultApp
	version Player
}

func (desktopApp) applyDefaults(user *UserSettings) {
	user.Resampler = sampling.OpenMPTResampler()
	user.Paula = sampling.PaulaDesktop
	user.OpenMPTOPL3, user.EnableNewNoteActions = true, true
}

func (app desktopApp) PrepareSong(data song.Data, _ *UserSettings) song.Data {
	if app.version == PlayerOpenMPT {
		return data
	}

	if source, ok := data.(interface{ S3MPlaybackCopy(S3MReplay) song.Data }); ok {
		early := app.version == PlayerOpenMPT120 || app.version == PlayerOpenMPT126
		return source.S3MPlaybackCopy(S3MReplay{
			OffsetWithoutInstrument: !early,
			OPLRealRetrig:           early,
			DeferOPLPorta:           app.version == PlayerOpenMPT132,
		})
	}

	return ITReplay{
		RestartPortaSample:  app.version == PlayerOpenMPT120,
		LegacyMultiSample:   app.version == PlayerOpenMPT120 || app.version == PlayerOpenMPT126,
		LegacyCombinedPorta: app.version != PlayerOpenMPT132,
	}.prepare(data)
}
