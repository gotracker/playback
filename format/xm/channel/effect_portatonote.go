package channel

import (
	"fmt"

	xmPanning "github.com/gotracker/playback/format/xm/panning"
	xmVolume "github.com/gotracker/playback/format/xm/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

// PortaToNote defines a portamento-to-note effect
type PortaToNote[TPeriod period.Period] uint16 // '3'

func (e PortaToNote[TPeriod]) String() string {
	return fmt.Sprintf("3%0.2x", uint16(e))
}

func (e PortaToNote[TPeriod]) RowStart(ch index.Channel, m machine.Machine[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]) error {
	return m.StartChannelPortaToNote(ch)
}

func (e PortaToNote[TPeriod]) Tick(ch index.Channel, m machine.Machine[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning], tick int) error {
	mem, err := machine.GetChannelMemory[*Memory](m, ch)
	if err != nil {
		return err
	}

	xx := mem.portaToNote.Coalesce(uint16(e))
	if tick == 0 || xx == 0 {
		return nil
	}

	return m.DoChannelPortaToNote(ch, period.Delta(xx)*4)
}

func (e PortaToNote[TPeriod]) TraceData() string {
	return e.String()
}

type delayedPorta[TPeriod period.Period] byte

func (e delayedPorta[TPeriod]) String() string    { return "F0" }
func (e delayedPorta[TPeriod]) TraceData() string { return e.String() }

func (e delayedPorta[TPeriod]) Tick(ch index.Channel, m machine.Machine[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning], tick int) error {
	if tick == int(e) {
		return nil
	}

	return PortaToNote[TPeriod](0).Tick(ch, m, tick)
}
