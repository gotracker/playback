package load

import (
	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/player/machine/instruction"
	"github.com/gotracker/playback/song"
)

type etxRow struct {
	layout.Row
	cells [etxChannels]etxCell
}

func etxPlaybackCell(pattern song.Pattern, line, lane int) *etxCell {
	row, ok := pattern[line].(*etxRow)
	if !ok {
		row = &etxRow{Row: pattern[line].(layout.Row)}
		pattern[line] = row
	}

	return &row.cells[lane]
}

func (row *etxRow) PlaybackChannel(slot int) song.ChannelData[volume.Volume] {
	cell := row.cells[slot]
	if !cell.limit && cell.slides == nil {
		return row.Row.PlaybackChannel(slot)
	}

	cell.Data = row.Row[slot]
	return cell
}

type etxCell struct {
	channel.Data
	limit  bool
	slides map[index.Order][etxSpeed]byte
}

func (cell etxCell) GetNote() note.Note {
	if cell.Note == 0xa0 {
		return note.Normal(120)
	}

	return cell.Data.GetNote()
}

func (cell etxCell) ToInstructions(player ultMachine, lane index.Channel, data song.Data) ([]instruction.Instruction, error) {
	commands, err := cell.Data.ToInstructions(player, lane, data)
	if err != nil {
		return nil, err
	}

	return append(commands, cell), nil
}

func (cell etxCell) TraceData() string { return cell.String() }

func (cell etxCell) Tick(lane index.Channel, player ultMachine, tick int) error {
	if cell.limit && tick == 0 {
		pitch, err := player.GetChannelPeriod(lane)
		if err != nil {
			return err
		}

		if pitch < etxMinPeriod {
			return player.SetChannelPeriod(lane, etxMinPeriod)
		}
	}

	if ticks, ok := cell.slides[player.GetPosition().Order]; ok && tick < len(ticks) {
		return player.SlideChannelVolume(lane, 0, float32(ticks[tick]))
	}

	return nil
}
