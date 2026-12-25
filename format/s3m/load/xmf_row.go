package load

import (
	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/instruction"
	"github.com/gotracker/playback/song"
)

type xmfRow struct {
	ultRow
	automatic bool
}

func xmfMODCommand(command byte) bool {
	switch command {
	case 'D', 'E', 'F', 'K', 'L', 'S':
		return true
	}

	return command >= '@'+channel.MODRetriggerCommand
}

func xmfPlaybackRows(data *layout.Song, automatic bool) {
	for _, pattern := range data.Patterns {
		for line, target := range pattern {
			var row ultRow
			switch source := target.(type) {
			case layout.Row:
				row.Row = source
			case *ultRow:
				row = *source
			}

			for lane, cell := range row.Row {
				if automatic || xmfMODCommand(cell.Command+'@') || xmfMODCommand(row.extra[lane].other) {
					pattern[line] = &xmfRow{ultRow: row, automatic: automatic}
					break
				}
			}
		}
	}
}

func (row *xmfRow) PlaybackChannel(slot int) song.ChannelData[volume.Volume] {
	cell, ok := row.extra[slot]
	if !ok {
		cell.Data = row.Row[slot]
	}

	return xmfCell{ultCell: cell, automatic: row.automatic}
}

type xmfCell struct {
	ultCell
	automatic bool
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

	if cell.automatic {
		memory, err := machine.GetChannelMemory[*channel.Memory](player, lane)
		if err != nil {
			return nil, err
		}

		switch {
		case cell.Command == 'G'-'@' || cell.Command == 'L'-'@' || cell.other == 'G' || cell.other == 'L':
			memory.XMFGlide = true
		case cell.HasNote() && cell.Note != 0xff:
			memory.XMFGlide = false
		case memory.XMFGlide:
			commands = append(commands, cell)
		}
	}

	return commands, nil
}

func (cell xmfCell) TraceData() string { return "G00" }

func (cell xmfCell) Tick(lane index.Channel, player ultMachine, tick int) error {
	return channel.PortaToNote(0).Tick(lane, player, tick)
}
