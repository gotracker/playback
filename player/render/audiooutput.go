package render

import (
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
)

type AudioOutput struct {
	DAC          *mixing.CardDAC
	VoiceDAC     *sampling.PaulaSettings
	ChannelLimit int
	Filter       PCMFilter
	buffer       mixing.MixBuffer
}

func (output *AudioOutput) SetPlaybackRate(rate int) {
	if output.VoiceDAC != nil {
		output.VoiceDAC.Rate = rate
	}

	if output.DAC != nil {
		output.DAC.SetPlaybackRate(rate)
	}

	if output.Filter != nil {
		output.Filter.SetPlaybackRate(rate)
	}
}

func (output *AudioOutput) SetFilter(stage filter.Filter, name string, enabled bool, params any) bool {
	if name != "amigalpf" || params != nil {
		return false
	}

	if output.VoiceDAC != nil {
		output.VoiceDAC.LED = enabled
		return true
	}

	if led, ok := stage.(interface{ SetLED(bool) }); ok {
		led.SetLED(enabled)
		return true
	}

	return false
}

func (output *AudioOutput) Stereo(frames []mixing.StereoFrame) {
	if output.DAC != nil {
		output.DAC.Stereo(frames)
	}

	if output.Filter != nil {
		output.Filter.Stereo(frames)
	}
}

func (output *AudioOutput) Premix(stems mixing.ChannelData, samples, channels int, reuse bool) mixing.ChannelData {
	if output.DAC == nil && output.Filter == nil {
		return stems
	}

	var buffer mixing.MixBuffer
	if reuse {
		buffer = output.buffer
	}

	buffer.Flatten(samples, []mixing.ChannelData{stems})
	if reuse {
		output.buffer = buffer
	}

	if output.DAC != nil {
		for index, value := range buffer {
			value.Channels = channels
			if channels == 1 {
				value.StaticMatrix[1] = value.StaticMatrix[0]
			} else {
				value = value.AsStereo()
			}

			pair := output.DAC.Process(mixing.StereoFrame{value.Get(0), value.Get(1)})
			buffer[index] = pair.ToChannels(channels)
		}
	}

	if output.Filter != nil {
		output.Filter.ProcessBuffer(buffer, channels)
	}

	unity := volume.Matrix{Channels: channels, StaticMatrix: volume.StaticMatrix{1, 1, 1, 1}}
	return append(stems[:0], mixing.Data{Data: buffer, PanMatrix: unity, Volume: 1, SamplesLen: samples})
}
