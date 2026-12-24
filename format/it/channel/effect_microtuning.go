package channel

import (
	"fmt"

	itPanning "github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

type microTuning[TPeriod period.Period] struct {
	command Command
	param   DataEffect
}

func (effect microTuning[TPeriod]) String() string {
	return fmt.Sprintf("%c%02x", effect.command+'@', effect.param)
}

func (effect microTuning[TPeriod]) TraceData() string { return effect.String() }

func (effect microTuning[TPeriod]) Tick(ch index.Channel, player machine.Machine[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning], tick int) error {
	smooth := effect.command == 0x1f
	if !smooth && tick != 0 {
		return nil
	}

	tuner, ok := player.(interface {
		SetChannelMicroTuning(index.Channel, int, int, int) error
		TicksLeftOnRow() int
	})
	if !ok {
		return nil
	}

	mem, err := machine.GetChannelMemory[*Memory](player, ch)
	if err != nil {
		return err
	}

	value, extended := machine.ExtendedParameter(player, ch, int(effect.param), 1)
	if !extended {
		value <<= 8
	}

	depth, ticks := 1, 1
	if mem.Shared != nil && mem.Shared.InstrumentMode {
		depth = int(mem.Shared.PitchWheelDepth)
	}
	if smooth {
		ticks = tuner.TicksLeftOnRow()
	}

	return tuner.SetChannelMicroTuning(ch, value-0x8000, depth, ticks)
}
