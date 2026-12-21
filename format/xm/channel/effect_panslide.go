package channel

import (
	"fmt"

	xmPanning "github.com/gotracker/playback/format/xm/panning"
	xmVolume "github.com/gotracker/playback/format/xm/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

// PanSlide defines a pan slide effect
type PanSlide[TPeriod period.Period] DataEffect // 'Pxx'

func (e PanSlide[TPeriod]) String() string {
	return fmt.Sprintf("P%0.2x", DataEffect(e))
}

func (e PanSlide[TPeriod]) Tick(ch index.Channel, m machine.Machine[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning], tick int) error {
	mem, err := machine.GetChannelMemory[*Memory](m, ch)
	if err != nil {
		return err
	}

	right, left := mem.panSlide.CoalesceXY(DataEffect(e))
	if tick == 0 {
		return nil
	}

	if right != 0 {
		return m.SlideChannelPan(ch, 1, float32(right))
	}

	return m.SlideChannelPan(ch, 1, -float32(left))
}

func (e PanSlide[TPeriod]) TraceData() string {
	return e.String()
}
