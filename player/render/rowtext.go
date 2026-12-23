package render

import (
	"strings"

	"github.com/gotracker/playback/song"
)

// RowText formats a row view model as a string.
type RowText[TChannelData song.ChannelDataIntf] struct {
	ViewModel  RowViewModel[TChannelData]
	longFormat bool
}

// FormatRowText builds a stringer from a populated view model.
func FormatRowText[TChannelData song.ChannelDataIntf](vm RowViewModel[TChannelData], longFormat bool) RowText[TChannelData] {
	return RowText[TChannelData]{
		ViewModel:  vm,
		longFormat: longFormat,
	}
}

func (rt RowText[TChannelData]) String() string {
	cells := rt.ViewModel.Channels
	if limit := rt.ViewModel.MaxChannels; limit > 0 && limit < len(cells) {
		cells = cells[:limit]
	}

	if len(cells) == 0 {
		return "||"
	}

	var row strings.Builder
	for index, cell := range cells {
		var text string
		if rt.longFormat {
			text = cell.String()
		} else {
			text = cell.ShortString()
		}

		if index == 0 {
			row.Grow(1 + len(cells)*(len(text)+1))
		}

		row.WriteByte('|')
		row.WriteString(text)
	}

	row.WriteByte('|')
	return row.String()
}
