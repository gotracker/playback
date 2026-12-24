package channel

import (
	"fmt"

	"github.com/gotracker/playback/filter"
	xmPanning "github.com/gotracker/playback/format/xm/panning"
	xmVolume "github.com/gotracker/playback/format/xm/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

type MIDIMacro[TPeriod period.Period] struct {
	command Command
	param   byte
}

func (effect MIDIMacro[TPeriod]) String() string {
	marker := 'Z'
	switch effect.command {
	case 0x0e:
		marker = 'E'
	case 0x24, 0x25:
		marker = '\\'
	}

	return fmt.Sprintf("%c%02x",
		marker,
		effect.param)
}

func (effect MIDIMacro[TPeriod]) TraceData() string { return effect.String() }

func (effect MIDIMacro[TPeriod]) RowStart(ch index.Channel, player machine.Machine[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]) error {
	if effect.command != 0x0e {
		return nil
	}

	memory, err := machine.GetChannelMemory[*Memory](player, ch)
	if err != nil {
		return err
	}

	memory.activeMacro = effect.param & 15
	return nil
}

func (effect MIDIMacro[TPeriod]) Tick(ch index.Channel, player machine.Machine[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning], tick int) error {
	if effect.command == 0x0e || effect.command == 0x23 && tick != 0 {
		return nil
	}

	memory, err := machine.GetChannelMemory[*Memory](player, ch)
	if err != nil {
		return err
	}

	var table *filter.MacroTable
	if memory.Shared != nil {
		table = memory.Shared.Macros
	}

	return table.ApplyTick(player, ch, memory.activeMacro, effect.param, false, effect.command != 0x23, &memory.lastMacroValue)
}
