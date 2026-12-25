package load

import (
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/song"
)

const medRelativeOffset = 0x29

type medOffsetRow struct {
	layout.Row[period.Hertz]
}

func (row *medOffsetRow) PlaybackChannelWithState(lane, _, previous, _, _ int) song.ChannelData[volume.Volume] {
	cell := row.Row[lane]
	if cell.Effect != medRelativeOffset {
		return cell
	}

	if cell.HasInstrument() {
		previous = cell.GetInstrument()
	}

	return medOffsetCell{medCell: cell, selected: previous}
}
