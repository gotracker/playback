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

func (scratch *monoBuffer) render(src sampling.SampleStream, out SampleFilter, pos sampling.Pos, step float32,
	frames int, write func(int, []volume.Volume)) (sampling.Pos, bool) {
	voice, ok := src.(MonoVoice)
	if !ok {
		return pos, false
	}

	channel, ok := out.(MonoChannel)
	if !ok {
		return pos, false
	}

	source, voiceStage, ok := voice.PrepareMonoVoice()
	if !ok || source == nil || !source.SupportsMono() {
		return pos, false
	}

	channelStage, ok := channel.PrepareMonoChannel()
	if !ok {
		return pos, false
	}

	for offset := 0; offset < frames; {
		size := min(frames-offset, len(scratch))
		buf := scratch[:size:size]
		pos = source.RenderMono(buf, pos, step)
		voiceStage.process(buf)
		channelStage.process(buf)
		write(offset, buf)
		offset += size
	}

	return pos, true
}

func (m *Mixer) MixMono(dst MixBuffer, pan panning.PanMixer, src sampling.SampleStream, out SampleFilter,
	pos sampling.Pos, step float32) (sampling.Pos, bool) {
	if m.DisableBlockVoices {
		return pos, false
	}

	if m.mono == nil {
		m.mono = new(monoBuffer)
	}

	return m.mono.render(src, out, pos, step, len(dst), func(offset int, buf []volume.Volume) {
		for idx, sample := range buf {
			dry := volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{sample.ApplySingle(1)}}
			dst[offset+idx].Accumulate(pan.ApplyToMatrix(dry))
		}
	})
}

func (m *StereoMixer) mixMono(src sampling.SampleStream, out SampleFilter, route StereoMatrix,
	pos sampling.Pos, step float32) (sampling.Pos, bool) {
	return m.mono.render(src, out, pos, step, len(m.Frames), func(offset int, buf []volume.Volume) {
		m.addMono(m.Frames[offset:offset+len(buf)], buf, route)
	})
}

func (m *StereoMixer) addMono(dst []StereoFrame, buf []volume.Volume, route StereoMatrix) {
	center, width := m.center, m.width
	if route[0][1] == 0 && route[1][0] == 0 {
		for idx, sample := range buf {
			sample = sample.ApplySingle(1)
			left, right := width.apply(sample.ApplySingle(center[0]), sample.ApplySingle(center[1]))
			dst[idx][0] += left.ApplySingle(route[0][0])
			dst[idx][1] += right.ApplySingle(route[1][1])
		}

		return
	}

	for idx, sample := range buf {
		sample = sample.ApplySingle(1)
		left, right := width.apply(sample.ApplySingle(center[0]), sample.ApplySingle(center[1]))
		dst[idx][0] += left.ApplySingle(route[0][0]) + right.ApplySingle(route[0][1])
		dst[idx][1] += left.ApplySingle(route[1][0]) + right.ApplySingle(route[1][1])
	}
}
