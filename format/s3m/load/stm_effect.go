package load

import (
	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/instruction"
	"github.com/gotracker/playback/song"
)

type stmMachine = machine.Machine[period.Amiga, volume.Volume, volume.FineVolume, volume.Volume, panning.Panning]

type stmEffectRow struct {
	layout.Row
	extra []instruction.Instruction
}

func (row *stmEffectRow) PlaybackChannel(lane int) song.ChannelData[volume.Volume] {
	if lane == 0 {
		return stmEffectCell{Data: row.Row[lane], extra: row.extra}
	}

	return row.Row.PlaybackChannel(lane)
}

type stmEffectCell struct {
	channel.Data
	extra []instruction.Instruction
}

func (cell stmEffectCell) ToInstructions(player stmMachine, lane index.Channel, data song.Data) ([]instruction.Instruction, error) {
	effects, err := cell.Data.ToInstructions(player, lane, data)
	if err != nil {
		return nil, err
	}

	return append(effects, cell.extra...), nil
}

type stmBPM byte

func (tempo stmBPM) RowStart(_ index.Channel, player stmMachine) error {
	return player.SetBPM(int(tempo))
}

func (tempo stmBPM) TraceData() string {
	return channel.SetTempo(tempo).TraceData()
}

func stmExtraCommand(target *song.Row, command, param byte) {
	const firstAbsoluteTempo = 32
	extended, ok := (*target).(*stmEffectRow)
	if !ok {
		row := (*target).(layout.Row)
		if command != 'T' || param >= firstAbsoluteTempo {
			for lane, cell := range row {
				if !cell.HasCommand() {
					setCommand(row, lane, command, param)
					return
				}
			}
		}

		extended = &stmEffectRow{Row: row}
		*target = extended
	}

	switch command {
	case 'A':
		extended.extra = append(extended.extra, channel.SetSpeed(param))
	case 'B':
		extended.extra = append(extended.extra, channel.OrderJump(param))
	case 'T':
		extended.extra = append(extended.extra, stmBPM(param))
	}
}
