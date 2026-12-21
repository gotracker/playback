package channel

import (
	"fmt"

	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

type MODRetrigger struct {
	Interval int
	HasNote  bool
}

func (e MODRetrigger) String() string {
	return fmt.Sprintf("E9%X", e.Interval)
}

func (e MODRetrigger) Tick(ch index.Channel, m machine.Machine[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning], tick int) error {
	if e.Interval == 0 || tick == 0 && e.HasNote || tick%e.Interval != 0 {
		return nil
	}

	return m.DoChannelRetrigger(ch, 0, false)
}

func (e MODRetrigger) TraceData() string {
	return e.String()
}
