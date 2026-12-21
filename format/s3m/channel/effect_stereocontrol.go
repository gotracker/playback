package channel

import (
	"fmt"

	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

// StereoControl defines a set stereo control effect
type StereoControl ChannelCommand // 'SAx'

func (e StereoControl) String() string {
	return fmt.Sprintf("S%0.2x", DataEffect(e))
}

func (e StereoControl) RowStart(ch index.Channel, m machine.Machine[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]) error {
	mem, err := machine.GetChannelMemory[*Memory](m, ch)
	if err != nil {
		return err
	}

	pan := mem.LegacyStereoPan
	if pan == 0 || e&15 > 7 {
		return nil
	}

	switch e & 15 {
	case 1, 3:
		pan = s3mPanning.MaxPanning - pan
	case 4, 5, 6, 7:
		pan = s3mPanning.DefaultPanning
	}

	return m.SetChannelPan(ch, pan)
}

func (e StereoControl) TraceData() string {
	return e.String()
}
