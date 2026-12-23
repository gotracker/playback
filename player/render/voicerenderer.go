package render

import (
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/voice"
)

type VoiceRenderer interface {
	Begin(rate, frames int)
	MixVoice(voice.Voice, volume.Volume) error
	OutputBuffer(frames int) []mixing.StereoFrame
	Render([]mixing.StereoFrame)
}
