package machine

import (
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/machine/instruction"
)

type instructionOrderStart[TPeriod Period, TGlobalVolume, TMixingVolume, TVolume Volume, TPanning Panning] interface {
	instruction.Instruction
	OrderStart(ch index.Channel, m Machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) DoInstructionOrderStart(ch index.Channel, i instruction.Instruction) error {
	ii, ok := i.(instructionOrderStart[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning])
	if !ok {
		return nil
	}

	return ii.OrderStart(ch, m)
}

type instructionRowStart[TPeriod Period, TGlobalVolume, TMixingVolume, TVolume Volume, TPanning Panning] interface {
	instruction.Instruction
	RowStart(ch index.Channel, m Machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) DoInstructionRowStart(ch index.Channel, i instruction.Instruction) error {
	ii, ok := i.(instructionRowStart[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning])
	if !ok {
		return nil
	}

	return ii.RowStart(ch, m)
}

type instructionTick[TPeriod Period, TGlobalVolume, TMixingVolume, TVolume Volume, TPanning Panning] interface {
	instruction.Instruction
	Tick(ch index.Channel, m Machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning], tick int) error
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) TicksLeftOnRow() int {
	cycle := max(m.tempo+m.extraTicks, 1)
	return cycle - m.ticker.current.Tick%cycle
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) DoInstructionTick(ch index.Channel, i instruction.Instruction) error {
	ii, ok := i.(instructionTick[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning])
	if !ok {
		return nil
	}

	tick := m.ticker.current.Tick
	if cycle := m.tempo + m.extraTicks; cycle > 0 && tick >= cycle && !m.ms.ContinuousDelayTicks {
		if _, once := i.(interface{ MODOncePerRow() }); once && m.ticker.mode == LoopMOD {
			return nil
		}

		tick %= cycle
	}

	return ii.Tick(ch, m, tick)
}

type instructionRowEnd[TPeriod Period, TGlobalVolume, TMixingVolume, TVolume Volume, TPanning Panning] interface {
	instruction.Instruction
	RowEnd(ch index.Channel, m Machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) DoInstructionRowEnd(ch index.Channel, i instruction.Instruction) error {
	ii, ok := i.(instructionRowEnd[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning])
	if !ok {
		return nil
	}

	return ii.RowEnd(ch, m)
}

type instructionOrderEnd[TPeriod Period, TGlobalVolume, TMixingVolume, TVolume Volume, TPanning Panning] interface {
	instruction.Instruction
	OrderEnd(ch index.Channel, m Machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) DoInstructionOrderEnd(ch index.Channel, i instruction.Instruction) error {
	ii, ok := i.(instructionOrderEnd[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning])
	if !ok {
		return nil
	}

	return ii.OrderEnd(ch, m)
}
