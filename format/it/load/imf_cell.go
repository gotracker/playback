package load

import (
	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine/instruction"
	"github.com/gotracker/playback/song"
)

type imfCell struct {
	channel.Data[period.Hertz]
	second mdlEffect
}

func (cell imfCell) ToInstructions(player mdlMachine, lane index.Channel, data song.Data) ([]instruction.Instruction, error) {
	first, err := cell.Data.ToInstructions(player, lane, data)
	if err != nil {
		return nil, err
	}

	next := cell.Data
	next.What &^= itfile.ChannelDataFlagVolPan
	cell.second.write(&next)
	second, err := next.ToInstructions(player, lane, data)
	return append(first, second...), err
}
