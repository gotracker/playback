package render

import (
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/song"
)

type RowStringer = song.RowStringer

func SnapshotRow[Row ~[]Cell, Cell song.ChannelData[Volume], Volume song.Volume, Settings song.ChannelSettings](
	row song.Row, channels int, longFormat bool, settings []Settings) RowStringer {
	view := NewRowViewModel[Cell](channels)
	limit := min(channels, len(settings))
	if cells, ok := row.(Row); ok {
		for slot := range min(len(cells), limit) {
			if settings[slot].IsEnabled() && !settings[slot].IsMuted() {
				view.Channels[slot] = cells[slot]
			}
		}
	} else {
		song.ForEachRowChannel(row, func(ch index.Channel, cell song.ChannelData[Volume]) (bool, error) {
			if int(ch) >= limit || !settings[ch].IsEnabled() || settings[ch].IsMuted() {
				return true, nil
			}

			switch value := any(cell).(type) {
			case Cell:
				view.Channels[ch] = value
			case *Cell:
				if value != nil {
					view.Channels[ch] = *value
				}
			}

			return true, nil
		})
	}

	return FormatRowText(view, longFormat)
}
