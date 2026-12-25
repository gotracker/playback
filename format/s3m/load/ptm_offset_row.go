package load

import (
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/song"
)

type ptmOffsetRow struct {
	layout.Row
	wide *[256]bool
}

func (row *ptmOffsetRow) PlaybackChannelWithState(lane, _, previous, _, _ int) song.ChannelData[volume.Volume] {
	cell := row.Row[lane]
	if cell.HasInstrument() {
		previous = cell.GetInstrument()
	}

	if cell.Command == 'O'-'@' && previous > 0 && previous < len(row.wide) && row.wide[previous] {
		return ptmWideOffset{Data: cell}
	}

	return cell
}
