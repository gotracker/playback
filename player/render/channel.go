package render

import (
	"github.com/gotracker/opl2"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/voice"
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

	v    voice.Voice
	vrem func() // function to call when voice is stopped/removed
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
}

func (c Channel[TPeriod]) GetVoice() voice.Voice {
	return c.v
}

func (c *Channel[TPeriod]) StartVoice(v voice.Voice, vrem func()) {
	c.StopVoice()
	c.v = v
	c.vrem = vrem
}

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

// ApplyFilter will apply the channel filter, if there is one.
func (c *Channel[TPeriod]) ApplyFilter(dry volume.Matrix) volume.Matrix {
	if dry.Channels == 0 {
		return dry
	}
	wet := dry
	if c.PluginFilter != nil {
		wet = c.PluginFilter.Filter(wet)
	}
	wet = wet.Apply(c.GlobalVolume)
	if c.OutputFilter != nil {
		wet = c.OutputFilter.Filter(wet)
	}
	return wet
}

func (c *Channel[TPeriod]) PrepareMonoChannel() (mixing.MonoStage, bool) {
	return mixing.NewMonoStage(c.PluginFilter, c.GlobalVolume, c.OutputFilter)
}

func (c *Channel[TPeriod]) PrepareBlockChannel() (mixing.BlockStage, bool) {
	return mixing.NewBlockStage(c.PluginFilter, c.GlobalVolume, c.OutputFilter)
}

func (Channel[TPeriod]) SetFilterEnvelopeValue(envVal uint8) {
}
