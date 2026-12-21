package channel

import (
	"fmt"

	itPanning "github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

// Tremor defines a tremor effect
type Tremor[TPeriod period.Period] DataEffect // 'I'

func (e Tremor[TPeriod]) String() string {
	return fmt.Sprintf("I%0.2x", DataEffect(e))
}

func (e Tremor[TPeriod]) Tick(ch index.Channel, m machine.Machine[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning], tick int) error {
	mem, err := machine.GetChannelMemory[*Memory](m, ch)
	if err != nil {
		return err
	}

	on, off := mem.Tremor(DataEffect(e))
	inst, err := m.GetChannelInstrument(ch)
	if err != nil || inst == nil || inst.GetLength().Pos == 0 {
		return err
	}

	active := mem.tremorMem.IsActive()
	if mem.tremorRemaining == 0 {
		duration := on
		if !active {
			duration = off
		}

		if mem.Shared.OldEffectMode {
			duration++
		}

		mem.tremorRemaining = max(1, int(duration))
	}

	mem.tremorRemaining--
	if mem.tremorRemaining == 0 {
		mem.tremorMem.ToggleAndReset()
	}

	return m.SetChannelVolumeActive(ch, active)
}

func (e Tremor[TPeriod]) RowEnd(ch index.Channel, m machine.Machine[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]) error {
	return m.SetChannelVolumeActive(ch, true)
}

func (e Tremor[TPeriod]) TraceData() string {
	return e.String()
}
