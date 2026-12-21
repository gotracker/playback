package channel

import (
	"fmt"

	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

// SetTempo defines a set tempo effect
type SetTempo ChannelCommand // 'T'

func (e SetTempo) String() string {
	return fmt.Sprintf("T%0.2x", DataEffect(e))
}

func (e SetTempo) Tick(ch index.Channel, m machine.Machine[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning], tick int) error {
	mem, err := machine.GetChannelMemory[*Memory](m, ch)
	if err != nil {
		return err
	}

	param := mem.tempo.Coalesce(DataEffect(e))
	if param >= 0x20 {
		if tick == 0 {
			return m.SetBPM(int(param))
		}
	} else if tick != 0 && param&0xf != 0 {
		delta := int(param & 0xf)
		if param < 0x10 {
			delta = -delta
		}

		return m.SlideBPM(delta)
	}

	return nil
}

func (e SetTempo) TraceData() string {
	return e.String()
}

type modTempo ChannelCommand

func (e modTempo) String() string    { return fmt.Sprintf("F%02X", DataEffect(e)) }
func (e modTempo) TraceData() string { return e.String() }

func (e modTempo) Tick(ch index.Channel, m machine.Machine[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning], tick int) error {
	if tick == 1 {
		return m.SetBPM(int(e))
	}

	return nil
}

func (e modTempo) RowEnd(ch index.Channel, m machine.Machine[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]) error {
	if m.GetPosition().Tick == 0 {
		return m.SetBPM(int(e))
	}

	return nil
}
