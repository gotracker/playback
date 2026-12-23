package song

import (
	"fmt"

	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/note"
)

// ChannelData is an interface for channel data
type ChannelDataIntf interface {
	HasNote() bool
	GetNote() note.Note

	HasInstrument() bool
	GetInstrument() int

	HasVolume() bool
	GetVolumeGeneric() volume.Volume

	HasCommand() bool

	Channel() uint8

	fmt.Stringer
	ShortString() string
}

type ChannelData[TVolume Volume] interface {
	ChannelDataIntf

	GetVolume() TVolume
}

func ExplicitVolume[TVolume Volume](data ChannelDataIntf) (TVolume, bool) {
	cell, ok := data.(ChannelData[TVolume])
	if !ok {
		return 0, false
	}

	return ExplicitChannelVolume(cell)
}

func ExplicitChannelVolume[TVolume Volume](cell ChannelData[TVolume]) (TVolume, bool) {
	if !cell.HasVolume() {
		return 0, false
	}

	level := cell.GetVolume()
	return level, !level.IsInvalid() && !level.IsUseInstrumentVol()
}
