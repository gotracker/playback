package channel

import (
	"fmt"

	itPanning "github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

// ChannelVolumeSlide defines a set channel volume effect
type ChannelVolumeSlide[TPeriod period.Period] DataEffect // 'Nxy'

func (e ChannelVolumeSlide[TPeriod]) String() string {
	return fmt.Sprintf("N%0.2x", DataEffect(e))
}

func (e ChannelVolumeSlide[TPeriod]) Tick(ch index.Channel, m machine.Machine[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning], tick int) error {
	mem, err := machine.GetChannelMemory[*Memory](m, ch)
	if err != nil {
		return err
	}

	x, y := mem.ChannelVolumeSlide(DataEffect(e))
	if delta := mixSlideDelta(x, y, tick); delta != 0 {
		return m.SlideChannelMixingVolume(ch, 1, 2*delta)
	}

	return nil
}

func mixSlideDelta(up, down DataEffect, tick int) float32 {
	switch {
	case tick == 0 && down == 0xf && up != 0:
		return float32(up)
	case tick == 0 && up == 0xf && down != 0:
		return -float32(down)
	case tick != 0 && down == 0:
		return float32(up)
	case tick != 0 && up == 0:
		return -float32(down)
	}

	return 0
}

func (e ChannelVolumeSlide[TPeriod]) TraceData() string {
	return e.String()
}
