package channel

import (
	"fmt"

	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

// SetGlobalVolume defines a set global volume effect
type SetGlobalVolume ChannelCommand // 'V'

func (e SetGlobalVolume) String() string {
	return fmt.Sprintf("V%0.2x", DataEffect(e))
}

func (e SetGlobalVolume) RowStart(ch index.Channel, m machine.Machine[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]) error {
	return m.SetGlobalVolume(s3mVolume.Volume(DataEffect(e)))
}

func (e SetGlobalVolume) TraceData() string {
	return e.String()
}

type mixVolume struct {
	command byte
	param   DataEffect
}

func (e mixVolume) String() string    { return fmt.Sprintf("%c%02x", e.command, e.param) }
func (e mixVolume) TraceData() string { return e.String() }

func (e mixVolume) Tick(ch index.Channel, m machine.Machine[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning], tick int) error {
	up, down := int(e.param>>4), int(e.param&15)
	var delta int
	switch {
	case e.command == 'M':
		if tick != 0 {
			return nil
		}

		delta = int(e.param)
	case down == 15 && up != 0:
		if tick == 0 {
			delta = up
		}

	case up == 15 && down != 0:
		if tick == 0 {
			delta = -down
		}

	case tick != 0:
		if up == 0 || down != 0 && e.command == 'N' {
			delta = -down
		} else {
			delta = up
		}
	}

	if delta == 0 && e.command != 'M' {
		return nil
	}

	if e.command == 'W' {
		return m.SlideGlobalVolume(1, float32(delta))
	}

	if control, ok := m.(interface {
		ApplyChannelGain(index.Channel, int, bool) error
	}); ok {
		return control.ApplyChannelGain(ch, delta, e.command == 'M')
	}

	return nil
}
