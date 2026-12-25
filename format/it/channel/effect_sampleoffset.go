package channel

import (
	"fmt"

	"github.com/gotracker/playback/mixing/sampling"

	itPanning "github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

// SampleOffset defines a sample offset effect
type SampleOffset[TPeriod period.Period] DataEffect // 'O'

func (e SampleOffset[TPeriod]) String() string {
	return fmt.Sprintf("O%0.2x", DataEffect(e))
}

func (e SampleOffset[TPeriod]) RowStart(ch index.Channel, m machine.Machine[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]) error {
	mem, err := machine.GetChannelMemory[*Memory](m, ch)
	if err != nil {
		return err
	}

	remembered := mem.SampleOffsetUnits(uint16(e))
	if position, extended := machine.ExtendedParameter(m, ch, int(e), 2); extended {
		return m.SetChannelPos(ch, sampling.Pos{Pos: position})
	}

	pos := sampling.Pos{Pos: mem.HighOffset + int(remembered)*0x100}
	mem.RememberNoteOffset(pos.Pos)
	return m.SetChannelPos(ch, pos)
}

func (mem *Memory) ClipOffsetAtEnd() bool {
	return mem.Shared != nil && mem.Shared.OldEffectMode
}

func (e SampleOffset[TPeriod]) TraceData() string {
	return e.String()
}
