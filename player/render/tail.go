package render

import (
	"math"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/mixer"
)

type voiceTail struct {
	offsets       *mixing.SampleOffsets
	endFrame      int
	remaining     int
	offsetFrames  int
	offset        volume.Matrix
	offsetPending bool
	channels      int
	instrument    int
	pan           panning.Position
	insert        filter.Filter
	insertGain    volume.Volume
	plugin        filter.Filter
	gain          volume.Volume
	output        filter.Filter
	gainRamp      mixing.StereoRamp
	stereoGain    bool
}

const offsetFloor = 1.0 / (1 << 20)

func offsetDuration(last volume.Matrix) int {
	var peak float64
	for lane := range last.Channels {
		peak = max(peak, math.Abs(float64(last.Get(lane))))
	}

	if peak <= offsetFloor || math.IsInf(peak, 0) || math.IsNaN(peak) {
		return 0
	}

	return int(math.Ceil(math.Log(offsetFloor/peak) / math.Log(255.0/256)))
}

func (tail *voiceTail) offsetDuration() int {
	if tail.stereoGain {
		return offsetDuration(tail.stereoOffset())
	}

	return offsetDuration(tail.offset)
}

func (c *Channel[TPeriod]) SetSampleOffsets(offsets *mixing.SampleOffsets) {
	c.tail.offsets = offsets
}

func (tail *voiceTail) stereoOffset() volume.Matrix {
	levels := tail.gainRamp.Target()
	pan := volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{levels[0], levels[1]}}
	return pan.ApplyToMatrix(tail.offset)
}

func (c *Channel[TPeriod]) TakeStereoOffset() mixing.StereoFrame {
	if !c.tail.stereoGain || c.tail.offsetFrames == 0 {
		return mixing.StereoFrame{}
	}

	last := c.tail.stereoOffset()
	c.CancelSampleEnd()
	return mixing.StereoFrame{last.Get(0), last.Get(1)}
}

func (tail *voiceTail) startOffset(last volume.Matrix) {
	tail.offset, tail.channels = last, last.Channels
	if tail.gainRamp.IntegerMixer && tail.offsets != nil && tail.remaining == 0 {
		pair := tail.stereoOffset()
		tail.offsets.Add(tail.endFrame, mixing.StereoFrame{pair.Get(0), pair.Get(1)})
		return
	}

	tail.offsetFrames = tail.offsetDuration()
	tail.offsetPending = tail.offsetFrames > 0
}

func (tail *voiceTail) addOffset(wet *volume.Matrix) {
	if tail.offsetPending {
		tail.offsetPending = false
		for lane := range tail.offset.Channels {
			tail.offset.Set(lane, tail.offset.Get(lane)-wet.Get(lane))
		}

		tail.offsetFrames = tail.offsetDuration()
		if tail.offsetFrames == 0 {
			return
		}
	}

	for lane := range tail.offset.Channels {
		value := tail.offset.Get(lane)
		value -= value / 256
		if value < offsetFloor && value > -offsetFloor {
			value = 0
		}

		tail.offset.Set(lane, value)
		wet.Set(lane, wet.Get(lane)+value)
	}

	tail.offsetFrames--
}

func tailFrames(stage filter.Filter) int {
	if effect, ok := stage.(interface{ TailFrames() int }); ok {
		return max(0, effect.TailFrames())
	}

	return 0
}

func (c *Channel[TPeriod]) prepareTail(samples int) {
	var channels int
	var insert filter.Filter
	if source, ok := c.v.(VirtualSource); ok {
		channels, insert = source.VirtualSample()
	}

	remaining := 0
	for _, stage := range [...]filter.Filter{insert, c.PluginFilter, c.OutputFilter} {
		remaining += min(tailFrames(stage), math.MaxInt-remaining)
	}

	if remaining == 0 {
		if c.tail.remaining != 0 || c.tail.offsetFrames != 0 {
			c.tail = voiceTail{}
		}

		return
	}

	source, ok := c.v.(voice.RenderSampler[TPeriod])
	if !ok || !source.IsActive() || samples == 0 {
		return
	}

	c.tail = voiceTail{
		remaining:  remaining,
		channels:   channels,
		pan:        source.GetFinalPan(),
		insert:     insert,
		insertGain: 1,
		plugin:     c.PluginFilter,
		gain:       c.GlobalVolume,
		output:     c.OutputFilter,
	}

	if post, ok := source.(interface{ PostInsertGain() volume.Volume }); ok {
		c.tail.insertGain = post.PostInsertGain()
	}

	if numbered, ok := c.v.(interface{ InstrumentNumber() int }); ok {
		c.tail.instrument = numbered.InstrumentNumber()
	}
}

func (c *Channel[TPeriod]) RecordSampleChannels(channels int) {
	if c.tail.remaining > 0 && channels > 0 {
		c.tail.channels = channels
	}
}

func (c *Channel[TPeriod]) TailFrames() int {
	if c.tail.channels <= 0 {
		return 0
	}

	return max(c.tail.remaining, c.tail.offsetFrames)
}

func (tail *voiceTail) InstrumentNumber() int { return tail.instrument }

func (tail *voiceTail) StereoGainRamp() *mixing.StereoRamp {
	if tail.stereoGain {
		return &tail.gainRamp
	}

	return nil
}

func (c *Channel[TPeriod]) SourceRoute(graph *mixing.BusGraph, slot int, draining bool) mixing.SourceRoute {
	if draining {
		return graph.SourceRoute(slot, &c.tail)
	}

	return graph.SourceRoute(slot, c.v)
}

func (tail *voiceTail) GetSample(sampling.Pos) volume.Matrix {
	silent := volume.Matrix{Channels: tail.channels}
	if tail.remaining > 0 && tail.insert != nil {
		return tail.insert.Filter(silent).Apply(tail.insertGain)
	}

	return silent
}

func (tail *voiceTail) ApplyFilter(input volume.Matrix) volume.Matrix {
	wet := input
	if tail.remaining > 0 {
		wet = applyFilters(input, tail.plugin, tail.gain, tail.output)
		tail.remaining--
		if tail.remaining == 0 {
			tail.insert, tail.plugin, tail.output = nil, nil, nil
		}
	}

	if tail.offsetFrames > 0 {
		tail.addOffset(&wet)
	}

	return wet
}

func (c *Channel[TPeriod]) DrainStereo(bus *mixing.StereoMixer, slot int) {
	bus.MixVoice(slot, c.tail.pan, &c.tail, &c.tail, sampling.Pos{}, 0)
}

func (c *Channel[TPeriod]) DrainPremix(center panning.PanMixer, details mixer.Details) *mixing.Data {
	data := details.PrepareData()
	for index := range min(c.TailFrames(), details.Samples) {
		sample := c.tail.ApplyFilter(c.tail.GetSample(sampling.Pos{})).Apply(1)
		data.Data[index].Accumulate(center.ApplyToMatrix(sample))
	}

	data.Volume = 1
	if c.tail.stereoGain {
		c.tail.gainRamp.ApplyStem(data, center)
		return data
	}

	if details.Buffer != nil {
		data.PanMatrix = details.Buffer.Pan.Set(details.Panmixer, c.tail.pan, details.StereoSeparation)
	} else {
		data.PanMatrix = details.Panmixer.GetMixingMatrix(c.tail.pan, details.StereoSeparation)
	}

	return data
}
