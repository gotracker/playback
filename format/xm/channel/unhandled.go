package channel

import (
	"fmt"

	xmPanning "github.com/gotracker/playback/format/xm/panning"
	xmVolume "github.com/gotracker/playback/format/xm/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

// UnhandledCommand is an unhandled command
type UnhandledCommand[TPeriod period.Period] struct {
	Command Command
	Info    DataEffect
}

func (e UnhandledCommand[TPeriod]) String() string {
	return fmt.Sprintf("%c%0.2x", e.Command.ToRune(), e.Info)
}

func (e UnhandledCommand[TPeriod]) Names() []string {
	return []string{
		fmt.Sprintf("UnhandledCommand(%s)", e.String()),
	}
}

func (e UnhandledCommand[TPeriod]) RowStart(ch index.Channel, m machine.Machine[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]) error {
	if !m.IgnoreUnknownEffect() {
		pos := m.GetPosition()
		return fmt.Errorf("XM order %d row %d channel %d: unhandled effect 0x%02X 0x%02X",
			pos.Order,
			pos.Row,
			ch,
			byte(e.Command),
			byte(e.Info))
	}

	return nil
}

func (e UnhandledCommand[TPeriod]) TraceData() string {
	return e.String()
}

////////

// UnhandledVolCommand is an unhandled volume command
type UnhandledVolCommand[TPeriod period.Period] struct {
	Vol xmVolume.VolEffect
}

func (e UnhandledVolCommand[TPeriod]) String() string {
	return fmt.Sprintf("v%0.2x", e.Vol)
}

func (e UnhandledVolCommand[TPeriod]) Names() []string {
	return []string{
		fmt.Sprintf("UnhandledVolCommand(%s)", e.String()),
	}
}

func (e UnhandledVolCommand[TPeriod]) RowStart(ch index.Channel, m machine.Machine[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]) error {
	if !m.IgnoreUnknownEffect() {
		pos := m.GetPosition()
		return fmt.Errorf("XM order %d row %d channel %d: unhandled volume command 0x%02X",
			pos.Order,
			pos.Row,
			ch,
			byte(e.Vol))
	}

	return nil
}

func (e UnhandledVolCommand[TPeriod]) TraceData() string {
	return e.String()
}
