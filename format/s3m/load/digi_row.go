package load

import (
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/song"
)

type digiRow struct {
	layout.Row
}

func (row digiRow) PlaybackChannel(lane int) song.ChannelData[volume.Volume] {
	cell := row.Row[lane]
	switch {
	case cell.HasNote() && cell.Note == 0xfe:
		return digiStop{Data: cell}
	case cell.MODEffect&0xff0 == 0xe30:
		return ultCell{Data: cell, reverse: true}
	case cell.MODEffect&0xff0 == 0xe80 || cell.Command == 'O'-'@':
		return digiOffset{Data: cell}
	default:
		return cell
	}
}
