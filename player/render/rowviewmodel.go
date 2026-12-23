package render

import "github.com/gotracker/playback/song"

// RowViewModel holds the channel data to be rendered.
type RowViewModel[TChannelData song.ChannelDataIntf] struct {
	Channels    []TChannelData
	MaxChannels int // <=0 means no limit
}

// NewRowViewModel creates an empty row view model with the requested channel capacity.
func NewRowViewModel[TChannelData song.ChannelDataIntf](channels int) RowViewModel[TChannelData] {
	return RowViewModel[TChannelData]{
		Channels:    make([]TChannelData, channels),
		MaxChannels: -1,
	}
}
