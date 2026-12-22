package channel

import (
	"fmt"

	itPanning "github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

type PanningSlide[TPeriod period.Period] DataEffect

func (e PanningSlide[TPeriod]) String() string { return fmt.Sprintf("P%02x", DataEffect(e)) }

func (e PanningSlide[TPeriod]) TraceData() string { return e.String() }

func (e PanningSlide[TPeriod]) Tick(ch index.Channel, m machine.Machine[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning], tick int) error {
	mem, err := machine.GetChannelMemory[*Memory](m, ch)
	if err != nil {
		return err
	}

	param := mem.PanningSlide(DataEffect(e))
	if delta := mixSlideDelta(param>>4, param&15, tick); delta != 0 {
		return m.SlideChannelPan(ch, 1, -4*delta)
	}
	return nil
}
