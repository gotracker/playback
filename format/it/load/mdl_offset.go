package load

import (
	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/format/it/panning"
	"github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/instruction"
	"github.com/gotracker/playback/song"
)

type mdlPlaybackRow struct {
	layout.Row[period.Hertz]
	keepVolume uint32
	offsets    [mdlMaxChannels]uint16
}

func (row *mdlPlaybackRow) PlaybackChannel(lane int) song.ChannelData[volume.Volume] {
	keep := row.keepVolume&(1<<lane) != 0
	if offset := row.offsets[lane]; offset != 0 || keep {
		return mdlPlaybackCell{Data: row.Row[lane], offset: offset, keepVolume: keep}
	}

	return row.Row.PlaybackChannel(lane)
}

func mdlKeepVolumes(patterns []song.Pattern, keep *[256][120]bool) {
	for _, pattern := range patterns {
		for index, row := range pattern {
			extra, extended := row.(*mdlPlaybackRow)
			cells, _ := row.(layout.Row[period.Hertz])
			if extended {
				cells = extra.Row
			}

			for lane, cell := range cells {
				if !cell.HasInstrument() || cell.HasVolume() || cell.Note >= 120 || !keep[cell.Instrument][cell.Note] {
					continue
				}

				if extra == nil {
					extra = &mdlPlaybackRow{Row: cells}
					pattern[index] = extra
				}

				extra.keepVolume |= 1 << lane
			}
		}
	}
}

type mdlPlaybackCell struct {
	channel.Data[period.Hertz]
	keepVolume bool
	offset     uint16
}

type mdlMachine = machine.Machine[period.Hertz, volume.FineVolume, volume.FineVolume, volume.Volume, panning.Panning]

func (cell mdlPlaybackCell) ToInstructions(player mdlMachine, lane index.Channel, data song.Data) ([]instruction.Instruction, error) {
	if cell.offset != 0 {
		return []instruction.Instruction{cell}, nil
	}

	effects, err := cell.Data.ToInstructions(player, lane, data)
	return append(effects, cell), err
}

func (cell mdlPlaybackCell) RowStart(lane index.Channel, player mdlMachine) error {
	if cell.keepVolume {
		level, err := player.GetChannelVolume(lane)
		if err != nil {
			return err
		}

		if err := player.SetChannelVolume(lane, level); err != nil {
			return err
		}
	}

	if cell.offset != 0 {
		memory, err := machine.GetChannelMemory[*channel.Memory](player, lane)
		if err != nil {
			return err
		}

		memory.SampleOffsetUnits(cell.offset)
		return player.SetChannelPos(lane, sampling.Pos{Pos: int(cell.offset) << 8})
	}

	return nil
}

func (cell mdlPlaybackCell) TraceData() string {
	return cell.String()
}
