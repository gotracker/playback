package channel

import (
	"fmt"

	xmPanning "github.com/gotracker/playback/format/xm/panning"
	xmVolume "github.com/gotracker/playback/format/xm/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

type KeyOff[TPeriod period.Period] struct {
	tick DataEffect
	fade bool
}

func (e KeyOff[TPeriod]) String() string { return fmt.Sprintf("K%02x", e.tick) }

func (e KeyOff[TPeriod]) TraceData() string { return e.String() }

func (e KeyOff[TPeriod]) Tick(ch index.Channel, m machine.Machine[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning], tick int) error {
	if tick != int(e.tick) {
		return nil
	}

	inst, err := m.GetChannelInstrument(ch)
	if err != nil || inst == nil {
		return err
	}

	if err := m.ChannelRelease(ch); err != nil {
		return err
	}

	if pcm, ok := inst.Inst.(*instrument.PCM[xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]); ok && pcm.VolEnv.Enabled {
		return nil
	}

	if e.fade {
		return m.ChannelFadeout(ch)
	}

	return m.SlideChannelVolume(ch, 0, 0)
}
