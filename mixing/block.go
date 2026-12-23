package mixing

import (
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
)

type BlockSource interface {
	BlockChannels() int
}

type fixedSource interface {
	RenderFixed(pos sampling.Pos, step sampling.Increment, dst [4][]volume.Volume) sampling.Pos
}

type StereoSource interface {
	BlockSource
	RenderStereo(left, right []volume.Volume, pos sampling.Pos, step float32) sampling.Pos
}

type QuadSource interface {
	BlockSource
	RenderQuad(dst [4][]volume.Volume, pos sampling.Pos, step float32) sampling.Pos
}

type BlockEffect interface {
	ProcessChannel(channel int, buf []volume.Volume)
}

type BlockStage struct {
	Before, After BlockEffect
	Gain          volume.Volume
}

func NewBlockStage(before filter.Filter, gain volume.Volume, after filter.Filter) (BlockStage, bool) {
	pre, ok := before.(BlockEffect)
	if before != nil && !ok {
		return BlockStage{}, false
	}

	post, ok := after.(BlockEffect)
	if after != nil && !ok {
		return BlockStage{}, false
	}

	return BlockStage{Before: pre, Gain: gain, After: post}, true
}

func (stage BlockStage) process(channel int, buf []volume.Volume) {
	if stage.Before != nil {
		stage.Before.ProcessChannel(channel, buf)
	}

	for idx, sample := range buf {
		buf[idx] = stage.Gain.ApplySingle(sample)
	}

	if stage.After != nil {
		stage.After.ProcessChannel(channel, buf)
	}
}

type BlockVoice interface {
	PrepareBlockVoice() (BlockSource, BlockStage, bool)
}

type BlockChannel interface {
	PrepareBlockChannel() (BlockStage, bool)
}

func recordBlockLayout(out SampleFilter, channels int) {
	if recorder, ok := out.(interface{ RecordSampleChannels(int) }); ok {
		recorder.RecordSampleChannels(channels)
	}
}

type blockBuffer []monoBuffer

func (scratch *blockBuffer) mix(src sampling.SampleStream, out SampleFilter, pos sampling.Pos, step sampling.Increment, frames int,
	stats *Telemetry, monoReason FallbackReason, write func(offset, size int, lanes blockBuffer)) (sampling.Pos, bool) {
	voice, ok := src.(BlockVoice)
	if !ok {
		stats.fallback(monoReason)
		return pos, false
	}

	channel, ok := out.(BlockChannel)
	if !ok {
		stats.fallback(FallbackChannel)
		return pos, false
	}

	source, voiceStage, ok := voice.PrepareBlockVoice()
	if !ok || source == nil {
		stats.fallback(FallbackVoiceStage)
		return pos, false
	}

	channelStage, ok := channel.PrepareBlockChannel()
	if !ok {
		stats.fallback(FallbackChannelStage)
		return pos, false
	}

	skipChannel := voiceStage.After == nil && channelStage == (BlockStage{Gain: 1})
	return scratch.render(source, pos, step, frames, stats, func(offset, size int, lanes blockBuffer) {
		if offset == 0 {
			recordBlockLayout(out, len(lanes))
		}

		for lane := range lanes {
			buf := lanes[lane][:size:size]
			voiceStage.process(lane, buf)
			if !skipChannel {
				channelStage.process(lane, buf)
				if channelStage.After != nil {
					cleanOutput(buf)
				}
			}
		}

		write(offset, size, lanes)
	})
}

func (scratch *blockBuffer) render(source BlockSource, pos sampling.Pos, step sampling.Increment, frames int,
	stats *Telemetry, write func(offset, size int, lanes blockBuffer)) (sampling.Pos, bool) {
	channels := source.BlockChannels()
	var stereo StereoSource
	var quad QuadSource
	switch channels {
	case 2:
		stereo, _ = source.(StereoSource)
	case 4:
		quad, _ = source.(QuadSource)
	}

	fixed, _ := source.(fixedSource)
	if stereo == nil && quad == nil || fixed == nil && float64(float32(step.Ratio())) != step.Ratio() {
		stats.fallback(FallbackSource)
		return pos, false
	}

	if len(*scratch) < channels {
		if stats != nil {
			stats.BufferGrowth++
		}

		*scratch = make(blockBuffer, channels)
	}

	lanes := (*scratch)[:channels]
	for offset := 0; offset < frames; {
		start := stats.startBlock()
		size := min(frames-offset, len(lanes[0]))
		var dst [4][]volume.Volume
		for lane := range lanes {
			dst[lane] = lanes[lane][:size:size]
		}

		switch {
		case fixed != nil:
			pos = fixed.RenderFixed(pos, step, dst)
		case stereo != nil:
			pos = stereo.RenderStereo(dst[0], dst[1], pos, float32(step.Ratio()))
		default:
			pos = quad.RenderQuad(dst, pos, float32(step.Ratio()))
		}

		write(offset, size, lanes)
		stats.finishBlock(start)
		offset += size
	}

	return pos, true
}

func (m *Mixer) MixVoice(dst MixBuffer, pan panning.PanMixer, src sampling.SampleStream, out SampleFilter,
	pos sampling.Pos, step float32) sampling.Pos {
	return m.MixVoiceFixed(dst, pan, src, out, pos, sampling.NewIncrement(float64(step)))
}

func (m *Mixer) MixVoiceFixed(dst MixBuffer, pan panning.PanMixer, src sampling.SampleStream, out SampleFilter,
	pos sampling.Pos, step sampling.Increment) sampling.Pos {
	next, mixed := m.mixBlocks(dst, pan, src, out, pos, step)
	if !mixed {
		for index := range dst {
			sample := out.ApplyFilter(src.GetSample(next.WithIncrement(step))).Apply(1)
			dst[index].Accumulate(pan.ApplyToMatrix(sample))
			next.Advance(step)
		}
	}

	return next
}

func (m *Mixer) MixBlocks(dst MixBuffer, pan panning.PanMixer, src sampling.SampleStream, out SampleFilter,
	pos sampling.Pos, step float32) (sampling.Pos, bool) {
	return m.mixBlocks(dst, pan, src, out, pos, sampling.NewIncrement(float64(step)))
}

func (m *Mixer) mixBlocks(dst MixBuffer, pan panning.PanMixer, src sampling.SampleStream, out SampleFilter,
	pos sampling.Pos, step sampling.Increment) (sampling.Pos, bool) {
	if m.DisableBlockVoices {
		m.Telemetry.fallback(FallbackDisabled)
		return pos, false
	}

	if pan == nil || (m.Channels != 1 && m.Channels != 2 && m.Channels != 4) {
		m.Telemetry.fallback(FallbackOutput)
		return pos, false
	}

	next, reason := m.mixMono(dst, pan, src, out, pos, step)
	if reason == noFallback {
		return next, true
	}

	return m.blockScratch().multi.mix(src, out, pos, step, len(dst), m.Telemetry, reason, func(offset, size int, lanes blockBuffer) {
		for idx := range size {
			dry := volume.Matrix{Channels: len(lanes)}
			for channel := range lanes {
				dry.StaticMatrix[channel] = lanes[channel][idx]
			}

			dst[offset+idx].Accumulate(pan.ApplyToMatrix(dry))
		}
	})
}

func (m *StereoMixer) addBlock(offset, size int, lanes blockBuffer, route StereoMatrix) {
	center := m.center
	diagonal := route[0][1] == 0 && route[1][0] == 0
	dst := m.Frames[offset : offset+size]
	if len(lanes) == 2 && diagonal {
		left, right := lanes[0][:size], lanes[1][:size]
		if center == (StereoFrame{1, 1}) {
			for index := range dst {
				dst[index][0] += left[index].ApplySingle(route[0][0])
				dst[index][1] += right[index].ApplySingle(route[1][1])
			}

			return
		}

		for index := range dst {
			dst[index][0] += left[index].ApplySingle(center[0]).ApplySingle(route[0][0])
			dst[index][1] += right[index].ApplySingle(center[1]).ApplySingle(route[1][1])
		}

		return
	}

	for idx := range dst {
		left, right := lanes[0][idx], lanes[1][idx]
		if len(lanes) == 4 {
			left = (left + lanes[2][idx]) / 2
			right = (right + lanes[3][idx]) / 2
		}

		left, right = left.ApplySingle(center[0]), right.ApplySingle(center[1])
		frame := &dst[idx]
		if diagonal {
			frame[0] += left.ApplySingle(route[0][0])
			frame[1] += right.ApplySingle(route[1][1])
		} else {
			frame[0] += left.ApplySingle(route[0][0]) + right.ApplySingle(route[0][1])
			frame[1] += left.ApplySingle(route[1][0]) + right.ApplySingle(route[1][1])
		}
	}
}
