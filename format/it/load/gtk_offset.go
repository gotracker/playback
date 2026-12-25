package load

import (
	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/format/it/panning"
	"github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/instruction"
	"github.com/gotracker/playback/song"
)

const graoumfOffsetUnit = 256

func (module *graoumfSong) offset(effect, param, key, inst byte) int {
	switch effect {
	case 0xba:
		return (int(param) + 15) / 16
	case 0xbb:
		return 1
	}

	value := int(effect&15)<<8 | int(param)
	if module.version > graoumfFalconVersion {
		return value
	}

	if sample := module.sample(key, inst); sample != nil {
		return graoumfOffset(value, int(sample.Length), int(sample.LoopBegin), sample.Flags.Is16Bit(), sample.Flags.IsLoopEnabled())
	}

	return max(1, value)
}

func graoumfOffset(offset, frames, loopStart int, wide, looping bool) int {
	if offset == 0 {
		return 1
	}

	if wide {
		offset /= 2
	}

	if looping && frames > 0 && offset*graoumfOffsetUnit > frames {
		return min((loopStart+8)/graoumfOffsetUnit, (frames-1)/graoumfOffsetUnit)
	}

	return offset
}

type graoumfOffsetRow struct {
	layout.Row[period.Hertz]
	positions []uint16
	modern    bool
	source    *graoumfSong
	dynamic   map[int]graoumfCommand
}

type graoumfCommand struct {
	cell          channel.Data[period.Hertz]
	effect, param byte
}

func (row *graoumfOffsetRow) PlaybackChannelWithState(lane, key, inst, speed, bpm int) song.ChannelData[volume.Volume] {
	command, ok := row.dynamic[lane]
	if !ok {
		return row.PlaybackChannel(lane)
	}

	cell := command.cell
	if cell.HasNote() {
		key = int(cell.Note)
	}

	if cell.HasInstrument() {
		inst = int(cell.Instrument)
	}

	if key < 0 || key >= 120 {
		key = 0
	}

	if command.effect>>4 == 9 {
		offset := row.source.offset(command.effect, command.param, byte(key), byte(inst))
		return graoumfOffsetCell{Data: row.Row[lane], offset: uint16(offset)}
	}

	if command.effect == 0xa9 {
		cell = row.Row[lane]
	}

	source := *row.source
	source.speed, source.bpm = speed, bpm
	source.effect(&cell, command.effect, command.param, byte(key), byte(inst))
	return cell
}

func (row *graoumfOffsetRow) PlaybackChannel(lane int) song.ChannelData[volume.Volume] {
	if position := row.positions[lane]; position != 0 {
		return graoumfOffsetCell{Data: row.Row[lane], offset: position - 1, modern: row.modern}
	}

	return row.Row.PlaybackChannel(lane)
}

type graoumfMachine = machine.Machine[period.Hertz, volume.FineVolume, volume.FineVolume, volume.Volume, panning.Panning]

type graoumfOffsetCell struct {
	channel.Data[period.Hertz]
	offset uint16
	modern bool
}

func (cell graoumfOffsetCell) ToInstructions(player graoumfMachine, lane index.Channel, _ song.Data) ([]instruction.Instruction, error) {
	if cell.modern {
		memory, err := machine.GetChannelMemory[*channel.Memory](player, lane)
		if err != nil {
			return nil, err
		}

		if cell.offset == 0 {
			cell.offset = uint16(memory.HighOffset / graoumfOffsetUnit)
		} else {
			memory.HighOffset = int(cell.offset) * graoumfOffsetUnit
		}
	}

	return []instruction.Instruction{cell}, nil
}

func (cell graoumfOffsetCell) RowStart(lane index.Channel, player graoumfMachine) error {
	return player.SetChannelPos(lane, sampling.Pos{Pos: int(cell.offset) * graoumfOffsetUnit})
}

func (cell graoumfOffsetCell) Tick(lane index.Channel, player graoumfMachine, tick int) error {
	if !cell.modern || tick != 0 {
		return nil
	}

	inst, err := player.GetChannelInstrument(lane)
	if err != nil || inst == nil {
		return err
	}

	if pcm, ok := inst.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning]); ok {
		if _, end, _ := pcm.PlaybackBounds(); int(cell.offset)*graoumfOffsetUnit >= end {
			return player.ChannelStop(lane)
		}
	}

	return nil
}

func (cell graoumfOffsetCell) TraceData() string {
	return cell.String()
}
