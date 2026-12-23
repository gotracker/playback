package settings

import (
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/player/render"
)

type gusHardware struct{ Platform }

var gusLinear = sampling.NewResamplerOverride(sampling.Linear)

func (card gusHardware) applyDefaults(user *UserSettings) {
	card.Platform.applyDefaults(user)
	user.beforeGUS, user.Resampler = user.Resampler, gusLinear
}

func (card gusHardware) newOutput(user *UserSettings, voices int) render.AudioOutput {
	budget := &user.VoiceBudget
	if user.UseHardwareLimits && len(user.Cards) < 2 && (budget.MaxPhysical == 0 || budget.MaxPhysical > 32) {
		budget.MaxPhysical = 32
	}

	if budget.MaxPhysical > 0 {
		voices = min(voices, budget.MaxPhysical)
	}

	return card.Platform.newOutput(user, voices)
}
