package settings

import (
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/song"
)

type PlayerApp interface {
	applyDefaults(*UserSettings)
	PrepareSong(song.Data, *UserSettings) song.Data
	NewPlayback(song.Data, *UserSettings) Playback
}

func isMODSong(data song.Data) bool {
	source, ok := data.(interface{ IsMOD() bool })
	return ok && source.IsMOD()
}

func (user *UserSettings) PreparePlayback(data song.Data) (song.Data, Playback) {
	user.ApplyPlayerDefaults()
	user.ApplyPlatformDefaults()
	data = user.Player.App().PrepareSong(data, user)
	data, mode := user.prepareFM(data)
	if provider, ok := data.(interface{ GetMixProfile() panning.MixProfile }); ok && user.MixProfile == panning.Default {
		user.MixProfile = provider.GetMixProfile()
	}

	user.originalMix = user.MixProfile == panning.Original
	user.MixProfile = user.MixProfile.Resolve(user.SoftPanning)
	if reverb, set := user.SongReverbOverride.Get(); set {
		user.SongReverb = reverb
	}

	playback := user.Player.App().NewPlayback(data, user)
	playback.OriginalMix, playback.FM = user.originalMix, mode
	return data, playback
}
