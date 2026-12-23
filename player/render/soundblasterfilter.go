package render

import (
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/mixing"
)

type SoundBlasterFilter struct{ filter.SoundBlasterLPF }

func (stage *SoundBlasterFilter) Stereo(frames []mixing.StereoFrame) {
	for index, pair := range frames {
		frames[index][0] = stage.ProcessChannel(0, pair[0])
		frames[index][1] = stage.ProcessChannel(1, pair[1])
	}
}

func (stage *SoundBlasterFilter) ProcessBuffer(buffer mixing.MixBuffer, channels int) {
	for index := range buffer {
		sample := &buffer[index]
		if sample.Channels == 0 {
			sample.Channels = channels
		} else if sample.Channels != channels {
			*sample = sample.ToChannels(channels)
		}

		for side := range channels {
			sample.StaticMatrix[side] = stage.ProcessChannel(side, sample.StaticMatrix[side])
		}
	}
}
