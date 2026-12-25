package load

import (
	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/instruction"
	"github.com/gotracker/playback/song"
)

type stpCell struct {
	ultCell
	row *stpRow
}

func (cell stpCell) ToInstructions(player ultMachine, lane index.Channel, data song.Data) ([]instruction.Instruction, error) {
	commands, err := cell.ultCell.ToInstructions(player, lane, data)
	if err != nil {
		return nil, err
	}

	memory, err := machine.GetChannelMemory[*channel.Memory](player, lane)
	if err != nil {
		return nil, err
	}

	number := cell.row.number
	if [4]bool{false, number%4 == 0, number%2 == 0, number%4 != 3}[memory.STPFraction] {
		commands = append(commands, channel.FinePatternDelay(1))
	}

	if cell.row.fraction != stpKeepFraction {
		memory.STPFraction = cell.row.fraction & 3
	}

	return commands, nil
}
