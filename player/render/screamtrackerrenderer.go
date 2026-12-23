package render

import (
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/voice"
)

type ScreamTrackerRenderer struct{ *mixing.ST3Mixer }

func (renderer ScreamTrackerRenderer) MixVoice(current voice.Voice, gain volume.Volume) error {
	if source, ok := current.(interface {
		MixST3(*mixing.ST3Mixer, volume.Volume) error
	}); ok {
		return source.MixST3(renderer.ST3Mixer, gain)
	}

	return nil
}
