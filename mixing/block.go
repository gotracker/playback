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

type blockBuffer []monoBuffer

func (scratch *blockBuffer) mix(src sampling.SampleStream, out SampleFilter, pos sampling.Pos, step float32, frames int,
	write func(offset, size int, lanes blockBuffer)) (sampling.Pos, bool) {
	voice, ok := src.(BlockVoice)
	if !ok {
		return pos, false
	}

	channel, ok := out.(BlockChannel)
	if !ok {
		return pos, false
	}

	source, voiceStage, ok := voice.PrepareBlockVoice()
	if !ok || source == nil {
		return pos, false
	}

	channelStage, ok := channel.PrepareBlockChannel()
	if !ok {
		return pos, false
	}

	return scratch.render(source, pos, step, frames, func(offset, size int, lanes blockBuffer) {
		for lane := range lanes {
			buf := lanes[lane][:size:size]
			voiceStage.process(lane, buf)
			channelStage.process(lane, buf)
		}

		write(offset, size, lanes)
	})
}

func (scratch *blockBuffer) render(source BlockSource, pos sampling.Pos, step float32, frames int,
	write func(offset, size int, lanes blockBuffer)) (sampling.Pos, bool) {
	channels := source.BlockChannels()
	var stereo StereoSource
	var quad QuadSource
	switch channels {
	case 2:
		stereo, _ = source.(StereoSource)
	case 4:
		quad, _ = source.(QuadSource)
	}

	if stereo == nil && quad == nil {
		return pos, false
	}

	if len(*scratch) < channels {
		*scratch = make(blockBuffer, channels)
	}

	lanes := (*scratch)[:channels]
	for offset := 0; offset < frames; {
		size := min(frames-offset, len(lanes[0]))
		if stereo != nil {
			pos = stereo.RenderStereo(lanes[0][:size:size], lanes[1][:size:size], pos, step)
		} else {
			var dst [4][]volume.Volume
			for lane := range dst {
				dst[lane] = lanes[lane][:size:size]
			}

			pos = quad.RenderQuad(dst, pos, step)
		}

		write(offset, size, lanes)
		offset += size
	}

	return pos, true
}

func (m *Mixer) MixBlocks(dst MixBuffer, pan panning.PanMixer, src sampling.SampleStream, out SampleFilter,
	pos sampling.Pos, step float32) (sampling.Pos, bool) {
	if m.DisableBlockVoices || pan == nil || (m.Channels != 1 && m.Channels != 2 && m.Channels != 4) {
		return pos, false
	}

	if next, ok := m.MixMono(dst, pan, src, out, pos, step); ok {
		return next, true
	}

	return m.blockScratch().multi.mix(src, out, pos, step, len(dst), func(offset, size int, lanes blockBuffer) {
		for idx := range size {
			dry := volume.Matrix{Channels: len(lanes)}
			for channel := range lanes {
				dry.StaticMatrix[channel] = lanes[channel][idx].ApplySingle(1)
			}

			dst[offset+idx].Accumulate(pan.ApplyToMatrix(dry))
		}
	})
}

func (m *StereoMixer) addBlock(offset, size int, lanes blockBuffer, route StereoMatrix) {
	center, width := m.center, m.width
	diagonal := route[0][1] == 0 && route[1][0] == 0
	for idx := range size {
		left, right := lanes[0][idx].ApplySingle(1), lanes[1][idx].ApplySingle(1)
		if len(lanes) == 4 {
			left = (left + lanes[2][idx].ApplySingle(1)) / 2
			right = (right + lanes[3][idx].ApplySingle(1)) / 2
		}

		left, right = width.apply(left.ApplySingle(center[0]), right.ApplySingle(center[1]))
		frame := &m.Frames[offset+idx]
		if diagonal {
			frame[0] += left.ApplySingle(route[0][0])
			frame[1] += right.ApplySingle(route[1][1])
		} else {
			frame[0] += left.ApplySingle(route[0][0]) + right.ApplySingle(route[0][1])
			frame[1] += left.ApplySingle(route[1][0]) + right.ApplySingle(route[1][1])
		}
	}
}
