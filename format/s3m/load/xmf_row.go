package load

import (
	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/machine/instruction"
	"github.com/gotracker/playback/song"
)

type xmfRow struct {
	ultRow
	glide map[index.Order]uint32
}

func xmfMODCommand(command byte) bool {
	switch command {
	case 'D', 'E', 'F', 'K', 'L', 'S':
		return true
	}

	return command >= '@'+channel.MODRetriggerCommand
}

func xmfPlaybackRows(data *layout.Song, automatic bool) {
	var active uint32
	for order, number := range data.OrderList {
		pattern := data.Patterns[number]
		for line, target := range pattern {
			var row ultRow
			switch source := target.(type) {
			case layout.Row:
				row.Row = source
			case *ultRow:
				row = *source
			case *xmfRow:
				row = source.ultRow
			}

			var explicit uint32
			var modCommand bool
			for lane, cell := range row.Row {
				other := row.extra[lane].other
				modCommand = modCommand || xmfMODCommand(cell.Command+'@') || xmfMODCommand(other)
				if !automatic {
					continue
				}

				if cell.Command == 'G'-'@' || cell.Command == 'L'-'@' || other == 'G' || other == 'L' {
					explicit |= 1 << lane
				} else if cell.HasNote() && cell.Note != 0xff {
					active &^= 1 << lane
				}
			}

			if mask := active &^ explicit; modCommand || mask != 0 {
				extended, ok := target.(*xmfRow)
				if !ok {
					extended = &xmfRow{ultRow: row}
					pattern[line] = extended
				}

				if mask != 0 {
					if extended.glide == nil {
						extended.glide = make(map[index.Order]uint32)
					}

					extended.glide[index.Order(order)] = mask
				}
			}

			active |= explicit
		}
	}
}

func (row *xmfRow) PlaybackChannel(slot int) song.ChannelData[volume.Volume] {
	cell, ok := row.extra[slot]
	if !ok {
		cell.Data = row.Row[slot]
	}

	return xmfCell{ultCell: cell, glide: row.glide}
}

type xmfCell struct {
	ultCell
	glide map[index.Order]uint32
}

func (cell xmfCell) ToInstructions(player ultMachine, lane index.Channel, _ song.Data) ([]instruction.Instruction, error) {
	var commands []instruction.Instruction
	if cell.HasCommand() {
		memory := channel.Memory{Shared: &channel.SharedMemory{ModCompatibility: true}}
		if effect := channel.EffectFactory(&memory, cell.Data); effect != nil {
			commands = append(commands, effect)
		}

		if cell.other != 0 {
			other := cell.Data
			other.Command, other.Info = cell.other-'@', channel.DataEffect(cell.param)
			if effect := channel.EffectFactory(&memory, other); effect != nil {
				commands = append(commands, effect)
			}
		}
	}

	if cell.glide[player.GetPosition().Order]&(1<<lane) != 0 {
		commands = append(commands, cell)
	}

	return commands, nil
}

func (cell xmfCell) TraceData() string { return "G00" }

func (cell xmfCell) Tick(lane index.Channel, player ultMachine, tick int) error {
	return channel.PortaToNote(0).Tick(lane, player, tick)
}
