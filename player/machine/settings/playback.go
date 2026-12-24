package settings

import (
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice/component"
)

type Playback struct {
	render.AudioOutput
	OriginalMix      bool
	InstantVolume    bool
	FM               FMMode
	InstrumentSource song.Data
	Resampler        *sampling.Resampler
	Renderer         render.VoiceRenderer
	ChannelPan       func(int) panning.Position
	TickSamples      func(rate, bpm int) int
	Timing           song.Timing
	NewOPL3Slots     func(component.OPLRegisters) *component.OPL3Slots
	Gains            GainPolicy
}
