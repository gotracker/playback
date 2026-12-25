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

type futureTick struct {
	pitch               period.Amiga
	key, sample, volume byte
	change, swap        bool
}

type futureRow struct {
	layout.Row
	ticks [][futureChannels]futureTick
}

func newFutureRow(ticks [][futureChannels]futureTick) futureRow {
	row := make(layout.Row, futureChannels)
	for lane, event := range ticks[0] {
		switch {
		case event.change && event.sample == 0:
			setNote(row, lane, 0xfe, 0)
		case event.swap:
			row[lane].Instrument = event.sample
		case event.change:
			setNote(row, lane, amfPitch(int(event.key)), event.sample)
		}

		if event.sample != 0 {
			setVolume(row, lane, event.volume)
		}
	}

	setCommand(row, 0, 'A', byte(len(ticks)))
	return futureRow{Row: row, ticks: ticks}
}

func (row futureRow) PlaybackChannel(slot int) song.ChannelData[volume.Volume] {
	return futureCell{Data: row.Row[slot], ticks: row.ticks}
}

type futureMachine = machine.Machine[period.Amiga, volume.Volume, volume.FineVolume, volume.Volume, panning.Panning]

type futureCell struct {
	channel.Data
	ticks [][futureChannels]futureTick
}

func (cell futureCell) ToInstructions(futureMachine, index.Channel, song.Data) ([]instruction.Instruction, error) {
	return []instruction.Instruction{cell}, nil
}

func (cell futureCell) TraceData() string { return cell.String() }

func (cell futureCell) RowStart(lane index.Channel, player futureMachine) error {
	if lane == 0 {
		return player.SetTempo(len(cell.ticks))
	}

	return nil
}

func (cell futureCell) Tick(lane index.Channel, player futureMachine, tick int) error {
	if tick >= len(cell.ticks) {
		return nil
	}

	event := cell.ticks[tick][lane]
	if event.sample == 0 {
		return nil
	}

	if err := player.SetChannelPeriod(lane, event.pitch); err != nil {
		return err
	}

	return player.SlideChannelVolume(lane, 0, float32(event.volume))
}
