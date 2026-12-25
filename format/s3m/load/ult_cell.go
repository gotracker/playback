package load

import (
	"fmt"

	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/instruction"
	"github.com/gotracker/playback/song"
)

type ultMachine = machine.Machine[period.Amiga, volume.Volume, volume.FineVolume, volume.Volume, panning.Panning]

type ultCell struct {
	channel.Data
	other, param byte
	offset       int
	reset        bool
	reverse      bool
}

func (cell ultCell) store(pattern song.Pattern, number, lane int) {
	row, extended := pattern[number].(*ultRow)
	if extended {
		row.Row[lane] = cell.Data
	} else {
		pattern[number].(layout.Row)[lane] = cell.Data
	}

	if cell.other == 0 && cell.offset == 0 && !cell.reset && !cell.reverse {
		return
	}

	if !extended {
		row = &ultRow{Row: pattern[number].(layout.Row), extra: make(map[int]ultCell)}
		pattern[number] = row
	}

	row.extra[lane] = cell
}

func (cell ultCell) ToInstructions(player ultMachine, lane index.Channel, data song.Data) ([]instruction.Instruction, error) {
	primary := cell.Data
	if cell.offset != 0 {
		primary.What &^= 0x80
	}

	commands, err := primary.ToInstructions(player, lane, data)
	if err != nil {
		return nil, err
	}

	if cell.other != 0 {
		secondary := cell.Data
		secondary.What &^= 0x40
		secondary.Command, secondary.Info = cell.other-'@', channel.DataEffect(cell.param)
		more, err := secondary.ToInstructions(player, lane, data)
		if err != nil {
			return nil, err
		}

		commands = append(commands, more...)
	}

	if cell.reset {
		commands = append(commands, channel.SetTempo(125))
	}

	if cell.reverse || cell.offset != 0 {
		commands = append(commands, cell)
	}

	return commands, nil
}

func (cell ultCell) TraceData() string {
	if cell.reverse {
		return "S9F"
	}

	return fmt.Sprintf("O%03X", cell.offset/256)
}

func (cell ultCell) RowStart(lane index.Channel, player ultMachine) error {
	if cell.offset != 0 && cell.Command == 'O'-'@' {
		memory, err := machine.GetChannelMemory[*channel.Memory](player, lane)
		if err != nil {
			return err
		}

		memory.SampleOffsetUnits(uint16(cell.offset / 256))
	}

	if cell.offset != 0 && cell.HasNote() && cell.Note < 0xfe {
		return player.SetChannelPos(lane, sampling.Pos{Pos: cell.offset})
	}

	return nil
}

func (cell ultCell) Tick(lane index.Channel, player ultMachine, tick int) error {
	if cell.reverse && tick == 0 {
		if control, ok := player.(interface {
			SetChannelReverse(index.Channel, bool, bool) error
		}); ok {
			return control.SetChannelReverse(lane, true, cell.HasNote() && cell.Note < 0xfe)
		}
	}

	return nil
}
