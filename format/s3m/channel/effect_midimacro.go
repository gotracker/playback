package channel

import (
	"fmt"

	"github.com/gotracker/playback/filter"
	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

type SetActiveMacro DataEffect

func (effect SetActiveMacro) String() string    { return fmt.Sprintf("S%02x", byte(effect)) }
func (effect SetActiveMacro) TraceData() string { return effect.String() }

func (effect SetActiveMacro) RowStart(ch index.Channel, player machine.Machine[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]) error {
	mem, err := machine.GetChannelMemory[*Memory](player, ch)
	if err == nil {
		mem.activeMacro = byte(effect & 15)
	}

	return err
}

type MIDIMacro DataEffect

func (effect MIDIMacro) String() string    { return fmt.Sprintf("Z%02x", byte(effect)) }
func (effect MIDIMacro) TraceData() string { return effect.String() }

func (effect MIDIMacro) Tick(ch index.Channel, player machine.Machine[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning], tick int) error {
	if tick != 0 {
		return nil
	}

	mem, err := machine.GetChannelMemory[*Memory](player, ch)
	if err != nil {
		return err
	}

	var table *filter.MacroTable
	if mem.Shared != nil {
		table = mem.Shared.Macros
	}

	return table.Apply(player, ch, mem.activeMacro, byte(effect), false)
}
