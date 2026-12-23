package machine

import (
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/output"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/voice/mixer"
)

type renderFrame struct {
	card           int
	draining       bool
	sampleGain     volume.Volume
	buffers        *renderBuffers
	renderRow      render.RowRender
	premix         output.PremixData
	details        mixer.Details
	centerAheadPan panning.PanMixer
	stereo         *mixing.StereoMixer
	workers        *mixing.VoiceWorkers
}

func (frame *renderFrame) silentData() mixing.Data {
	details := frame.details
	var samples mixing.MixBuffer
	if details.Buffer != nil {
		samples = details.PrepareData().Data
	} else {
		samples = details.Mix.NewMixBuffer(details.Samples)
	}

	return mixing.Data{Data: samples, PanMatrix: frame.centerAheadPan, SamplesLen: details.Samples}
}

func (frame *renderFrame) centerPan(profile panning.MixProfile) panning.PanMixer {
	if profile.Tracker() && frame.details.Panmixer.NumChannels() <= 2 {
		unity := volume.Matrix{
			Channels:     frame.details.Panmixer.NumChannels(),
			StaticMatrix: volume.StaticMatrix{1, 1},
		}

		if frame.buffers != nil {
			frame.buffers.unity = unity
			return &frame.buffers.unity
		}

		return unity
	}

	if frame.buffers != nil {
		return frame.buffers.center.Set(frame.details.Panmixer, panning.CenterAhead, 1)
	}

	return frame.details.Panmixer.GetMixingMatrix(panning.CenterAhead, 1)
}

func (frame *renderFrame) workerJobs() []mixing.VoiceJob {
	if frame.workers == nil || frame.draining {
		return nil
	}

	if frame.stereo != nil {
		if frame.stereo.DisableBlockVoices || frame.stereo.Route != nil {
			return nil
		}
	} else if frame.details.Mix.DisableBlockVoices {
		return nil
	}

	return frame.workers.Jobs(frame.details.Samples)
}
