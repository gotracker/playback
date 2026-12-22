package machine

import (
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
)

type soundBlasterMix struct {
	filter.SoundBlasterLPF
	buffer mixing.MixBuffer
	unity  volume.Matrix
}

func (mix *soundBlasterMix) stereo(frames []mixing.StereoFrame) {
	for idx, pair := range frames {
		frames[idx][0] = mix.ProcessChannel(0, pair[0])
		frames[idx][1] = mix.ProcessChannel(1, pair[1])
	}
}

func (mix *soundBlasterMix) premix(frame renderFrame, stems mixing.ChannelData) mixing.ChannelData {
	var buffer mixing.MixBuffer
	if frame.buffers != nil {
		buffer = mix.buffer
	}

	buffer.Flatten(frame.details.Samples, []mixing.ChannelData{stems})
	if frame.buffers != nil {
		mix.buffer = buffer
	}

	channels := frame.details.Mix.Channels
	for idx := range buffer {
		sample := &buffer[idx]
		sample.Channels = channels
		for side := range channels {
			sample.StaticMatrix[side] = mix.ProcessChannel(side, sample.StaticMatrix[side])
		}
	}

	if mix.unity.Channels != channels {
		mix.unity.Channels = channels
		for side := range channels {
			mix.unity.StaticMatrix[side] = 1
		}
	}

	return append(stems[:0], mixing.Data{
		Data:       buffer,
		PanMatrix:  mix.unity,
		Volume:     1,
		SamplesLen: len(buffer),
	})
}
