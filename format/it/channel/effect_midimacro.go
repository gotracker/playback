package channel

import (
	"fmt"

	"github.com/gotracker/playback/filter"
	itPanning "github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

type filterPolicy[TPeriod period.Period] DataEffect

func (e filterPolicy[TPeriod]) String() string    { return fmt.Sprintf("S%02x", byte(e)) }
func (e filterPolicy[TPeriod]) TraceData() string { return e.String() }

func (e filterPolicy[TPeriod]) RowStart(ch index.Channel, m machine.Machine[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]) error {
	if state, ok := m.(interface{ SetLocalFilters(bool) }); ok {
		state.SetLocalFilters(e&1 != 0)
	}

	return nil
}

type MacroTable = filter.MacroTable

type SetActiveMacro[TPeriod period.Period] DataEffect

func (e SetActiveMacro[TPeriod]) String() string { return fmt.Sprintf("S%02x", DataEffect(e)) }

func (e SetActiveMacro[TPeriod]) TraceData() string { return e.String() }

func (e SetActiveMacro[TPeriod]) RowStart(ch index.Channel, m machine.Machine[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]) error {
	mem, err := machine.GetChannelMemory[*Memory](m, ch)
	if err == nil {
		mem.activeMacro = DataEffect(e) & 15
	}

	return err
}

type MIDIMacro[TPeriod period.Period] DataEffect

func (e MIDIMacro[TPeriod]) String() string { return fmt.Sprintf("Z%02x", DataEffect(e)) }

func (e MIDIMacro[TPeriod]) TraceData() string { return e.String() }

func (e MIDIMacro[TPeriod]) Tick(ch index.Channel, m machine.Machine[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning], tick int) error {
	if tick != 0 {
		return nil
	}

	return e.apply(ch, m, false)
}

func (e MIDIMacro[TPeriod]) apply(ch index.Channel, m machine.Machine[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning], smooth bool) error {
	mem, err := machine.GetChannelMemory[*Memory](m, ch)
	if err != nil {
		return err
	}

	var table *MacroTable
	var extended bool
	if mem.Shared != nil {
		table, extended = mem.Shared.Macros, mem.Shared.ExtendedFilterRange
	}

	return table.ApplyTick(m, ch, byte(mem.activeMacro), byte(e), extended, smooth, &mem.lastMacroValue)
}

type SmoothMIDI[TPeriod period.Period] DataEffect

func (e SmoothMIDI[TPeriod]) String() string    { return fmt.Sprintf("\\%02x", byte(e)) }
func (e SmoothMIDI[TPeriod]) TraceData() string { return e.String() }

func (e SmoothMIDI[TPeriod]) Tick(ch index.Channel, m machine.Machine[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning], tick int) error {
	return MIDIMacro[TPeriod](e).apply(ch, m, true)
}
