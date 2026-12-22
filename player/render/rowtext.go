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
	vm := rt.ViewModel
	maxChannels := vm.MaxChannels
	if maxChannels <= 0 {
		maxChannels = len(vm.Channels)
	}

	items := make([]string, 0, len(vm.Channels))
	for index, cell := range vm.Channels {
		if index >= maxChannels {
			break
		}

		if rt.longFormat {
			items = append(items, cell.String())
		} else {
			items = append(items, cell.ShortString())
		}
	}

	return "|" + strings.Join(items, "|") + "|"
}
