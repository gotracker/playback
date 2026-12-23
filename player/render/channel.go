package render

import (
	"github.com/gotracker/opl2"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/component"
	"github.com/gotracker/playback/voice/mixer"
)

type ChannelIntf interface {
	ApplyFilter(dry volume.Matrix) volume.Matrix
	GetPremixVolume() volume.Volume
}

// Channel is the important bits to make output to a particular downmixing channel work
type Channel[TPeriod period.Period] struct {
	PluginFilter filter.Filter
	OutputFilter filter.Filter
	GetOPL2Chip  func() *opl2.Chip
	GlobalVolume volume.Volume // this is the channel's version of the GlobalVolume

	v          voice.Voice
	generation uint64
	vrem       func() // function to call when voice is stopped/removed
	fadeLength int
	fadeLeft   int
	endAfter   int
	tail       voiceTail
}

func (c *Channel[TPeriod]) RenderAndTick(pc period.PeriodConverter[TPeriod], centerAheadPan panning.PanMixer, details mixer.Details) (*mixing.Data, error) {
	c.prepareFilters(details)
	return voice.RenderAndTick(c.v, pc, centerAheadPan, details, c)
}

// RenderStereoAndTick adds one channel directly to the current stereo bus.
func (c *Channel[TPeriod]) RenderStereoAndTick(pc period.PeriodConverter[TPeriod],
	details mixer.Details, bus *mixing.StereoMixer, slot int) error {
	c.prepareFilters(details)
	return voice.RenderStereoAndTick(c.v, pc, details, c, bus, slot)
}

func (c *Channel[TPeriod]) prepareFilters(details mixer.Details) {
	if filt := c.PluginFilter; filt != nil {
		filt.SetPlaybackRate(details.SampleRate)
	}

	if filt := c.OutputFilter; filt != nil {
		filt.SetPlaybackRate(details.SampleRate)
	}

	c.prepareTail(details.Samples)
}

func (c Channel[TPeriod]) GetVoice() voice.Voice {
	return c.v
}

func (c *Channel[TPeriod]) StartVoice(v voice.Voice, vrem func()) {
	c.StopVoice()
	c.BeginNote()
	c.v = v
	c.vrem = vrem
}

func (c *Channel[TPeriod]) BeginNote() {
	c.generation++
	c.fadeLeft = 0
	c.endAfter = 0
	c.tail = voiceTail{}
}

func (c *Channel[TPeriod]) CancelSampleEnd() {
	c.endAfter = 0
	c.tail.offsetFrames = 0
	c.tail.offsetPending = false
	c.tail.offset = volume.Matrix{}
}

func (c *Channel[TPeriod]) PrepareSampleEnd(frames int, pan panning.Position) {
	c.endAfter = frames
	c.tail.endFrame = frames
	c.tail.pan = pan
	if ramp := mixing.VoiceRamp(c.v); ramp != nil {
		c.tail.gainRamp = ramp.FinishAt(frames)
		c.tail.stereoGain = true
	}

	if numbered, ok := c.v.(interface{ InstrumentNumber() int }); ok {
		c.tail.instrument = numbered.InstrumentNumber()
	}
}

func (c *Channel[TPeriod]) Generation() uint64 { return c.generation }

func (c *Channel[TPeriod]) StopVoice() {
	if c.v == nil {
		return
	}

	current, fn := c.v, c.vrem
	c.v, c.vrem = nil, nil
	current.Stop()

	if fn != nil {
		fn()
	}
}

type VirtualSource interface {
	VirtualSample() (channels int, insert filter.Filter)
}

type resettable interface{ ResetHistory() }

func (c *Channel[TPeriod]) ParallelSource() voice.RenderSampler[TPeriod] {
	return c.PrepareParallel(&mixing.VoiceJob{})
}

func (c *Channel[TPeriod]) PrepareParallel(job *mixing.VoiceJob) voice.RenderSampler[TPeriod] {
	if c.PluginFilter != nil || c.OutputFilter != nil || c.fadeLeft > 0 || c.TailFrames() > 0 {
		return nil
	}

	source, ok := c.v.(interface {
		voice.RenderSampler[TPeriod]
		VirtualSource
		CanRenderParallel() bool
	})
	if !ok || !source.IsActive() || !source.CanRenderParallel() {
		return nil
	}

	channels, insert := source.VirtualSample()
	if !job.SaveInsert(insert) {
		return nil
	}

	const cursorCost = 1
	laneCost := 2*min(4, max(1, component.InterpolationCost(source))) - cursorCost
	if insert != nil {
		laneCost += 2
	}

	job.Weight = uint8(cursorCost + min(4, max(1, channels))*laneCost)
	return source
}

func (c *Channel[TPeriod]) CanVirtualize(allowReset bool) bool {
	source, ok := c.v.(VirtualSource)
	if !ok {
		return false
	}

	if reader, ok := source.(interface{ CanSkipSamples() bool }); ok && !reader.CanSkipSamples() {
		return false
	}

	channels, insert := source.VirtualSample()
	if channels <= 0 {
		return false
	}

	for _, stage := range [...]filter.Filter{insert, c.PluginFilter, c.OutputFilter} {
		if stage != nil {
			if _, ok := stage.(resettable); !allowReset || !ok || tailFrames(stage) > 0 {
				return false
			}
		}
	}

	return true
}

func (c *Channel[TPeriod]) ResetHistory() {
	var insert filter.Filter
	if source, ok := c.v.(VirtualSource); ok {
		_, insert = source.VirtualSample()
	}

	for _, stage := range [...]filter.Filter{insert, c.PluginFilter, c.OutputFilter} {
		if state, ok := stage.(resettable); ok {
			state.ResetHistory()
		}
	}

	c.fadeLeft = 0
}

func (c *Channel[TPeriod]) FadeIn(frames int) {
	c.fadeLength, c.fadeLeft = frames, frames
}

func applyFilters(dry volume.Matrix, plugin filter.Filter, gain volume.Volume, output filter.Filter) volume.Matrix {
	if dry.Channels == 0 {
		return dry
	}

	wet := dry
	if plugin != nil {
		wet = plugin.Filter(wet)
	}

	wet = wet.Apply(gain)
	if output != nil {
		wet = output.Filter(wet)
	}

	return wet
}

// ApplyFilter will apply the channel filter, if there is one.
func (c *Channel[TPeriod]) ApplyFilter(dry volume.Matrix) volume.Matrix {
	c.RecordSampleChannels(dry.Channels)
	wet := applyFilters(dry, c.PluginFilter, c.GlobalVolume, c.OutputFilter)
	if c.fadeLeft > 0 {
		c.fadeLeft--
		wet = wet.Apply(volume.Volume(c.fadeLength-c.fadeLeft) / volume.Volume(c.fadeLength))
	}

	if c.endAfter > 0 {
		c.endAfter--
		if c.endAfter == 0 {
			c.tail.startOffset(wet)
		}
	} else if c.tail.offsetFrames > 0 {
		c.tail.addOffset(&wet)
	}

	return wet
}

func (c *Channel[TPeriod]) PrepareMonoChannel() (mixing.MonoStage, bool) {
	if c.fadeLeft > 0 || c.endAfter > 0 {
		return mixing.MonoStage{}, false
	}

	return mixing.NewMonoStage(c.PluginFilter, c.GlobalVolume, c.OutputFilter)
}

func (c *Channel[TPeriod]) PrepareBlockChannel() (mixing.BlockStage, bool) {
	if c.fadeLeft > 0 || c.endAfter > 0 {
		return mixing.BlockStage{}, false
	}

	return mixing.NewBlockStage(c.PluginFilter, c.GlobalVolume, c.OutputFilter)
}

func (Channel[TPeriod]) SetFilterEnvelopeValue(envVal uint8) {
}
