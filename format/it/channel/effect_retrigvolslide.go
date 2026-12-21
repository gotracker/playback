package channel

import (
	"fmt"

	itPanning "github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

// RetrigVolumeSlide defines a retriggering volume slide effect
type RetrigVolumeSlide[TPeriod period.Period] DataEffect // 'Q'

func (e RetrigVolumeSlide[TPeriod]) String() string {
	return fmt.Sprintf("Q%0.2x", DataEffect(e))
}

func (e RetrigVolumeSlide[TPeriod]) Tick(ch index.Channel, m machine.Machine[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning], tick int) error {
	mem, err := machine.GetChannelMemory[*Memory](m, ch)
	if err != nil {
		return err
	}

	level, interval := mem.RetrigVolumeSlide(DataEffect(e))
	if tick == 0 && mem.retrigNote && m.GetPosition().Tick == 0 {
		mem.retrigCount = interval
		return nil
	}

	if mem.retrigCount > 1 {
		mem.retrigCount--
		return nil
	}

	mem.retrigCount = interval
	return m.DoChannelRetrigger(ch, uint8(level), false)
}

func (e RetrigVolumeSlide[TPeriod]) TraceData() string {
	return e.String()
}
