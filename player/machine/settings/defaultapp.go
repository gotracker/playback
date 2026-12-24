package settings

import (
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice/component"
)

type defaultApp struct{}

func (defaultApp) applyDefaults(*UserSettings) {}

func (defaultApp) PrepareSong(data song.Data, _ *UserSettings) song.Data {
	return data
}

func (app defaultApp) NewPlayback(data song.Data, user *UserSettings) Playback {
	return app.newPlayback(data, user, data.GetNumChannels(), nil)
}

func (defaultApp) newPlayback(data song.Data, user *UserSettings, voices int, fallback *sampling.Resampler) Playback {
	if user.cardVoices > 0 {
		voices = user.cardVoices
	}

	hardware := user.Platform.hardware()
	playback := Playback{
		AudioOutput: hardware.newOutput(user, voices),
		NewOPL3Slots: func(chip component.OPLRegisters) *component.OPL3Slots {
			return &component.OPL3Slots{Chip: chip}
		},
	}

	playback.Filter = hardware.newFilter(data, user)
	if source, ok := data.(interface{ GetTiming() song.Timing }); ok {
		playback.Timing = source.GetTiming()
	}

	if clock, ok := data.(interface{ GetTickSamples(int, int) int }); ok && !playback.Timing.Extended() {
		playback.TickSamples = clock.GetTickSamples
	}

	if !user.Resampler.OverridesMetadata() {
		if provider, ok := data.(interface{ GetResampler() *sampling.Resampler }); ok && !fallback.OverridesMetadata() {
			playback.Resampler = provider.GetResampler()
		}

		if playback.Resampler == nil && playback.VoiceDAC == nil {
			playback.Resampler = fallback
		}
	}

	if playback.Resampler == nil {
		playback.Resampler = user.Resampler
		if source, ok := data.(interface{ IsAmiga() bool }); ok && source.IsAmiga() && user.Paula != sampling.PaulaOff && user.Paula <= sampling.PaulaAuto {
			playback.VoiceDAC = &sampling.PaulaSettings{Model: user.Paula}
		}
	}

	return playback
}
