package channel

import (
	"fmt"

	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

// NoteCut defines a note cut effect
type NoteCut ChannelCommand // 'SCx'

func (e NoteCut) String() string {
	return fmt.Sprintf("S%0.2x", DataEffect(e))
}

func (e NoteCut) Tick(ch index.Channel, m machine.Machine[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning], tick int) error {
	if tick != int(e&0xf) {
		return nil
	}

	mem, err := machine.GetChannelMemory[*Memory](m, ch)
	if err != nil {
		return err
	}

	if mem.Shared.usesMODEffects() {
		return m.SlideChannelVolume(ch, 0, 0)
	}

	if tick != 0 {
		return m.ChannelStop(ch)
	}

	return nil
}

func (e NoteCut) TraceData() string {
	return e.String()
}
