package load

import (
	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/instruction"
	"github.com/gotracker/playback/song"
)

type digiOffset struct {
	channel.Data
}

func (cell digiOffset) ToInstructions(ultMachine, index.Channel, song.Data) ([]instruction.Instruction, error) {
	return []instruction.Instruction{cell}, nil
}

func (cell digiOffset) TraceData() string { return cell.String() }

func (cell digiOffset) RowStart(lane index.Channel, player ultMachine) error {
	memory, err := machine.GetChannelMemory[*channel.Memory](player, lane)
	if err != nil {
		return err
	}

	var low, high channel.DataEffect
	if cell.Command == 'O'-'@' {
		low = memory.SampleOffset(cell.Info)
	} else {
		high = cell.Info
	}

	high = memory.LastNonZero(high) & 15
	if !cell.HasNote() || cell.Note >= 0xfe {
		return nil
	}

	position := int(high)<<16 | int(low)<<8
	if cell.Command != 'O'-'@' {
		if control, ok := player.(interface {
			SetChannelHighOffset(index.Channel, int) error
		}); ok {
			return control.SetChannelHighOffset(lane, position)
		}
	}

	return player.SetChannelPos(lane, sampling.Pos{Pos: position})
}
