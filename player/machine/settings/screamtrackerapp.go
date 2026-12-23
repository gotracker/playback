package settings

import (
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice/component"
)

type screamTrackerApp struct {
	defaultApp
	version Player
}

func (player Player) IsScreamTracker() bool {
	_, ok := player.App().(screamTrackerApp)
	return ok
}

func (screamTrackerApp) applyDefaults(user *UserSettings) {
	user.Quirks.Profile.Set(string(PlayerST321))
	user.Resampler = sampling.NewResamplerOverride(sampling.Nearest)
}

func (app screamTrackerApp) PrepareSong(data song.Data, user *UserSettings) song.Data {
	if isMODSong(data) {
		return data
	}

	if source, ok := data.(interface {
		ST3RackCopy(Player, *UserSettings) song.Data
	}); ok && len(user.Cards) > 1 {
		if prepared := source.ST3RackCopy(app.version, user); prepared != nil {
			return prepared
		}

		user.Player = PlayerDefault
		return data
	}

	if source, ok := data.(interface {
		ST3VersionCopy(Player, Platform, bool) song.Data
	}); ok {
		if prepared := source.ST3VersionCopy(app.version, user.Platform, user.UseHardwareLimits); prepared != nil {
			return prepared
		}

		user.Player = PlayerDefault
		return data
	}

	if source, ok := data.(interface {
		ST3PlaybackCopy(Platform, bool) song.Data
	}); ok {
		if prepared := source.ST3PlaybackCopy(user.Platform, user.UseHardwareLimits); prepared != nil {
			return prepared
		}

		user.Player = PlayerDefault
	}
	return data
}

func (app screamTrackerApp) NewPlayback(data song.Data, user *UserSettings) Playback {
	source, ok := data.(interface{ ST3Master() uint8 })
	if !ok || isMODSong(data) {
		playback := app.defaultApp.NewPlayback(data, user)
		clock := mixing.NewST3Clock(playback.DAC)
		playback.TickSamples = clock.TickSamples
		playback.InstantVolume = true
		return playback
	}

	voices := data.GetNumChannels()
	if header, ok := data.(interface{ GUSVoices() int }); ok && user.Platform.IsGUS() {
		voices = header.GUSVoices()
	}

	playback := app.newPlayback(data, user, voices, sampling.NewResamplerOverride(sampling.Nearest))
	master := source.ST3Master()
	var mixer *mixing.ST3Mixer
	switch {
	case user.Platform.PaulaModel() != sampling.PaulaOff:
		if user.UseHardwareLimits {
			playback.VoiceDAC = &sampling.PaulaSettings{Model: user.Paula}
			return playback
		}

		playback.VoiceDAC = nil
		mixer = mixing.NewST3PaulaMixer(master, user.Paula)
	case !user.Platform.UsesST3SoundBlaster() && playback.DAC != nil:
		mixer = mixing.NewST3CardMixer(master, playback.DAC, user.Platform.IsGUS())
		playback.DAC = nil
	default:
		mixer = mixing.NewST3Mixer(master, user.SBProStereo)
		playback.DAC = nil
	}

	playback.Renderer = render.ScreamTrackerRenderer{ST3Mixer: mixer}
	playback.TickSamples = mixer.TickSamples
	playback.Gains.GlobalOnVoices = true
	playback.NewOPL3Slots = func(chip component.OPLRegisters) *component.OPL3Slots {
		return &component.OPL3Slots{Chip: chip, ST3: true}
	}

	return playback
}
