package load

import (
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/song"
)

const stpKeepFraction = 0xff

type stpRow struct {
	ultRow
	number   int
	fraction byte
}

func (row *stpRow) PlaybackChannel(slot int) song.ChannelData[volume.Volume] {
	if slot != 0 {
		return row.ultRow.PlaybackChannel(slot)
	}

	cell, ok := row.extra[slot]
	if !ok {
		cell.Data = row.Row[slot]
	}

	return stpCell{ultCell: cell, row: row}
}
