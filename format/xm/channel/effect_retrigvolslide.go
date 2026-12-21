package channel

import (
	"fmt"

	xmPanning "github.com/gotracker/playback/format/xm/panning"
	xmVolume "github.com/gotracker/playback/format/xm/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

// RetrigVolumeSlide defines a retriggering volume slide effect
type RetrigVolumeSlide[TPeriod period.Period] DataEffect // 'R'

func (e RetrigVolumeSlide[TPeriod]) String() string {
	return fmt.Sprintf("R%0.2x", DataEffect(e))
}

func (e RetrigVolumeSlide[TPeriod]) Tick(ch index.Channel, m machine.Machine[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning], tick int) error {
	mem, err := machine.GetChannelMemory[*Memory](m, ch)
	if err != nil {
		return err
	}

	level := mem.retrigLevel.Coalesce(DataEffect(e >> 4))
	interval := mem.retrigSpeed.Coalesce(DataEffect(e & 0xf))
	if tick == 0 {
		if mem.retrigInst {
			mem.retrigCount = 1
		}

		if mem.retrigNonzeroVolume {
			return nil
		}
	}

	if mem.retrigCount < uint8(interval) || tick == 0 && mem.retrigNote {
		mem.retrigCount++
		return nil
	}

	mem.retrigCount = 1
	if mem.retrigVolume {
		level = 0
	}

	return m.DoChannelRetrigger(ch, uint8(level), false)
}

func (e RetrigVolumeSlide[TPeriod]) TraceData() string {
	return e.String()
}
