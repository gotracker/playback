package load

import (
	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/channel"
	"github.com/gotracker/playback/format/it/panning"
	"github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/instruction"
	"github.com/gotracker/playback/song"
)

type medOffsetCell struct {
	medCell
	selected int
	position int
}

func (cell medOffsetCell) ToInstructions(player mdlMachine, lane index.Channel, data song.Data) ([]instruction.Instruction, error) {
	primary := cell.medCell
	primary.What &^= itfile.ChannelDataFlagCommand
	commands, err := primary.ToInstructions(player, lane, data)
	if err != nil || cell.selected == 0 {
		return commands, err
	}

	inst, _ := data.GetInstrument(cell.selected, note.Semitone(cell.Note))
	if inst == nil {
		return commands, nil
	}

	if pcm, ok := inst.GetData().(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning]); ok {
		_, end, _ := pcm.PlaybackBounds()
		cell.position = int(int64(end) * int64(cell.EffectParameter) / 256)
		commands = append(commands, cell)
	}

	return commands, nil
}

func (cell medOffsetCell) RowStart(lane index.Channel, player mdlMachine) error {
	memory, err := machine.GetChannelMemory[*channel.Memory](player, lane)
	if err != nil {
		return err
	}

	memory.RememberNoteOffset(cell.position)
	return player.SetChannelPos(lane, sampling.Pos{Pos: cell.position})
}

func (cell medOffsetCell) TraceData() string { return cell.String() }
