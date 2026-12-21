package channel

import (
	"fmt"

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

type MacroTable struct {
	Parameterized [16][32]byte
	Fixed         [128][32]byte
}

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

type macroFilter interface {
	SetChannelITFilter(index.Channel, uint8, uint8, bool) error
}

func (e MIDIMacro[TPeriod]) Tick(ch index.Channel, m machine.Machine[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning], tick int) error {
	target, ok := m.(macroFilter)
	if tick != 0 || !ok {
		return nil
	}

	mem, err := machine.GetChannelMemory[*Memory](m, ch)
	if err != nil {
		return err
	}

	var table *MacroTable
	var extended bool
	if mem.Shared != nil {
		table, extended = mem.Shared.Macros, mem.Shared.ExtendedFilterRange
	}

	value := uint8(e)
	if table == nil {
		switch {
		case value < 0x80 && mem.activeMacro == 0:
			return target.SetChannelITFilter(ch, 0x80|value, 0, extended)
		case value >= 0x80 && value < 0x90:
			return target.SetChannelITFilter(ch, 0, 0x80|(value-0x80)*8, extended)
		}

		return nil
	}

	macro := &table.Parameterized[mem.activeMacro]
	if value >= 0x80 {
		macro = &table.Fixed[value-0x80]
	}

	return runFilterMacro(target, ch, macro, value, extended)
}

func runFilterMacro(target macroFilter, ch index.Channel, macro *[32]byte, param uint8, extended bool) error {
	var message uint32
	var digits int
	for _, token := range macro {
		switch {
		case token == 0:
			return nil
		case token == ' ' || token == '\t':
			continue
		case token == 'z' || token == 'Z':
			message = message<<8 | uint32(param)
			digits += 2
		case token >= '0' && token <= '9':
			message = message<<4 | uint32(token-'0')
			digits++
		case token >= 'A' && token <= 'F':
			message = message<<4 | uint32(token-'A'+10)
			digits++
		default:
			digits = 0
			continue
		}

		if digits < 8 || digits%2 != 0 || message>>16 != 0xf0f0 || uint8(message) > 127 {
			continue
		}

		var cutoff, resonance uint8
		switch uint8(message >> 8) {
		case 0:
			cutoff = 0x80 | uint8(message)
		case 1:
			resonance = 0x80 | uint8(message)
		case 2:
			if mode, ok := target.(interface {
				SetChannelITFilterMode(index.Channel, bool, bool) error
			}); ok && uint8(message) < 0x20 {
				if err := mode.SetChannelITFilterMode(ch, message&0x10 != 0, extended); err != nil {
					return err
				}
			}

			continue
		default:
			continue
		}

		if err := target.SetChannelITFilter(ch, cutoff, resonance, extended); err != nil {
			return err
		}
	}

	return nil
}
