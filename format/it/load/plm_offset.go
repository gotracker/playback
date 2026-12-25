package load

import (
	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine/instruction"
	"github.com/gotracker/playback/song"
)

type sampleStartRow struct {
	layout.Row[period.Hertz]
	starts map[int]int
	speed  byte
}

func (row *sampleStartRow) PlaybackChannel(lane int) song.ChannelData[volume.Volume] {
	position, start := row.starts[lane]
	var speed byte
	if lane == 0 {
		speed = row.speed
	}

	if !start && speed == 0 {
		return row.Row.PlaybackChannel(lane)
	}

	return sampleStartCell{Data: row.Row[lane], start: start, position: position, speed: speed}
}

type sampleStartCell struct {
	channel.Data[period.Hertz]
	start    bool
	position int
	speed    byte
}

func (cell sampleStartCell) HasCommand() bool {
	return true
}

func (cell sampleStartCell) ToInstructions(player mdlMachine, lane index.Channel, data song.Data) ([]instruction.Instruction, error) {
	effects, err := cell.Data.ToInstructions(player, lane, data)
	return append(effects, cell), err
}

func (cell sampleStartCell) RowStart(lane index.Channel, player mdlMachine) error {
	if cell.speed != 0 {
		if err := player.SetTempo(int(cell.speed)); err != nil {
			return err
		}
	}

	if cell.start {
		return player.SetChannelPos(lane, sampling.Pos{Pos: cell.position})
	}

	return nil
}

func (cell sampleStartCell) TraceData() string {
	return cell.String()
}
