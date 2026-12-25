package load

import (
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/song"
)

type ultRow struct {
	layout.Row
	extra map[int]ultCell
}

func (row *ultRow) PlaybackChannel(slot int) song.ChannelData[volume.Volume] {
	if cell, ok := row.extra[slot]; ok {
		return cell
	}

	return row.Row.PlaybackChannel(slot)
}
