package mixing

import (
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
)

type MonoSource interface {
	SupportsMono() bool
	RenderMono(dst []volume.Volume, pos sampling.Pos, step float32) sampling.Pos
}

type MonoEffect interface {
	ProcessMono([]volume.Volume)
}

type MonoStage struct {
	Before, After MonoEffect
	Gain          volume.Volume
}

func NewMonoStage(before filter.Filter, gain volume.Volume, after filter.Filter) (MonoStage, bool) {
	pre, ok := before.(MonoEffect)
	if before != nil && !ok {
		return MonoStage{}, false
	}

	post, ok := after.(MonoEffect)
	if after != nil && !ok {
		return MonoStage{}, false
	}

	return MonoStage{Before: pre, Gain: gain, After: post}, true
}

type MonoVoice interface {
	PrepareMonoVoice() (MonoSource, MonoStage, bool)
}

type MonoChannel interface {
	PrepareMonoChannel() (MonoStage, bool)
}

func (stage MonoStage) process(buf []volume.Volume) {
	if stage.Before != nil {
		stage.Before.ProcessMono(buf)
	}

	for idx, sample := range buf {
		buf[idx] = stage.Gain.ApplySingle(sample)
	}

	if stage.After != nil {
		stage.After.ProcessMono(buf)
	}
}

type monoBuffer [128]volume.Volume

func cleanOutput(buf []volume.Volume) {
	for index, sample := range buf {
		buf[index] = sample.ApplySingle(1)
	}
}

func (scratch *monoBuffer) render(src sampling.SampleStream, out SampleFilter, pos sampling.Pos, step sampling.Increment,
	frames int, stats *Telemetry, write func(int, []volume.Volume)) (sampling.Pos, FallbackReason) {
	voice, ok := src.(MonoVoice)
	if !ok {
		return pos, FallbackVoice
	}

	channel, ok := out.(MonoChannel)
	if !ok {
		return pos, FallbackChannel
	}

	source, voiceStage, ok := voice.PrepareMonoVoice()
	if !ok || source == nil {
		return pos, FallbackVoiceStage
	}

	fixed, _ := source.(fixedSource)
	if !source.SupportsMono() || fixed == nil && float64(float32(step.Ratio())) != step.Ratio() {
		return pos, FallbackSource
	}

	channelStage, ok := channel.PrepareMonoChannel()
	if !ok {
		return pos, FallbackChannelStage
	}

	if frames > 0 {
		recordBlockLayout(out, 1)
	}

	skipChannel := voiceStage.After == nil && channelStage == (MonoStage{Gain: 1})
	for offset := 0; offset < frames; {
		start := stats.startBlock()
		size := min(frames-offset, len(scratch))
		buf := scratch[:size:size]
		if fixed != nil {
			pos = fixed.RenderFixed(pos, step, [4][]volume.Volume{buf})
		} else {
			pos = source.RenderMono(buf, pos, float32(step.Ratio()))
		}

		voiceStage.process(buf)
		if !skipChannel {
			channelStage.process(buf)
			if channelStage.After != nil {
				cleanOutput(buf)
			}
		}

		write(offset, buf)
		stats.finishBlock(start)
		offset += size
	}

	return pos, noFallback
}

func (m *Mixer) MixMono(dst MixBuffer, pan panning.PanMixer, src sampling.SampleStream, out SampleFilter,
	pos sampling.Pos, step float32) (sampling.Pos, bool) {
	next, reason := m.mixMono(dst, pan, src, out, pos, sampling.NewIncrement(float64(step)))
	if reason != noFallback {
		m.Telemetry.fallback(reason)
	}

	return next, reason == noFallback
}

func (m *Mixer) mixMono(dst MixBuffer, pan panning.PanMixer, src sampling.SampleStream, out SampleFilter,
	pos sampling.Pos, step sampling.Increment) (sampling.Pos, FallbackReason) {
	if m.DisableBlockVoices {
		return pos, FallbackDisabled
	}

	return m.blockScratch().mono.render(src, out, pos, step, len(dst), m.Telemetry, func(offset int, buf []volume.Volume) {
		for idx, sample := range buf {
			dry := volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{sample}}
			dst[offset+idx].Accumulate(pan.ApplyToMatrix(dry))
		}
	})
}

func (m *StereoMixer) mixMono(src sampling.SampleStream, out SampleFilter, route StereoMatrix, ramp *StereoRamp,
	pos sampling.Pos, step sampling.Increment) (sampling.Pos, FallbackReason) {
	return m.mono.render(src, out, pos, step, len(m.Frames), m.Telemetry, func(offset int, buf []volume.Volume) {
		if ramp != nil {
			for index, sample := range buf {
				frame := offset + index
				gain := ramp.at(frame)
				m.Frames[frame][0] += sample.ApplySingle(gain[0])
				m.Frames[frame][1] += sample.ApplySingle(gain[1])
			}

			return
		}

		m.addMono(m.Frames[offset:offset+len(buf)], buf, route)
	})
}

func (m *StereoMixer) addMono(dst []StereoFrame, buf []volume.Volume, route StereoMatrix) {
	center := m.center
	if route[0][1] == 0 && route[1][0] == 0 {
		if center == (StereoFrame{1, 1}) {
			for idx, sample := range buf {
				dst[idx][0] += sample.ApplySingle(route[0][0])
				dst[idx][1] += sample.ApplySingle(route[1][1])
			}

			return
		}

		for idx, sample := range buf {
			left, right := sample.ApplySingle(center[0]), sample.ApplySingle(center[1])
			dst[idx][0] += left.ApplySingle(route[0][0])
			dst[idx][1] += right.ApplySingle(route[1][1])
		}

		return
	}

	for idx, sample := range buf {
		left, right := sample.ApplySingle(center[0]), sample.ApplySingle(center[1])
		dst[idx][0] += left.ApplySingle(route[0][0]) + right.ApplySingle(route[0][1])
		dst[idx][1] += left.ApplySingle(route[1][0]) + right.ApplySingle(route[1][1])
	}
}
