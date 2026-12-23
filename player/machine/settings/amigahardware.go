package settings

import (
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/player/render"
)

type amigaHardware struct{ Platform }

func (amigaHardware) newOutput(user *UserSettings, _ int) render.AudioOutput {
	var output render.AudioOutput
	if user.Paula != sampling.PaulaOff {
		output.VoiceDAC = &sampling.PaulaSettings{Model: user.Paula}
	}

	if user.UseHardwareLimits {
		output.ChannelLimit = 4
	}

	return output
}
