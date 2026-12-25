package load

import (
	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/instruction"
	"github.com/gotracker/playback/song"
)

type ptmWideOffset struct {
	channel.Data
}

func (cell ptmWideOffset) ToInstructions(ultMachine, index.Channel, song.Data) ([]instruction.Instruction, error) {
	return []instruction.Instruction{cell}, nil
}

func (cell ptmWideOffset) TraceData() string { return cell.String() }

func (cell ptmWideOffset) RowStart(lane index.Channel, player ultMachine) error {
	memory, err := machine.GetChannelMemory[*channel.Memory](player, lane)
	if err != nil {
		return err
	}

	units := memory.SampleOffset(cell.Info)
	if !cell.HasNote() || cell.Note >= 0xfe {
		return nil
	}

	return player.SetChannelPos(lane, sampling.Pos{Pos: int(units) * 128})
}
