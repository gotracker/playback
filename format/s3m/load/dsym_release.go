package load

import (
	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/machine/instruction"
	"github.com/gotracker/playback/song"
)

type dsymRelease struct {
	channel.Data
}

func (cell dsymRelease) ToInstructions(ultMachine, index.Channel, song.Data) ([]instruction.Instruction, error) {
	return []instruction.Instruction{cell}, nil
}

func (dsymRelease) TraceData() string {
	return "32 000"
}

func (dsymRelease) Tick(lane index.Channel, player ultMachine, tick int) error {
	if tick == 0 {
		return player.ChannelRelease(lane)
	}

	return nil
}
