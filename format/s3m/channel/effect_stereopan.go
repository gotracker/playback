package channel

import (
	"fmt"

	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

type StereoPan DataEffect

func (pan StereoPan) String() string {
	return fmt.Sprintf("X%02x", byte(pan))
}

func (pan StereoPan) Tick(ch index.Channel, player machine.Machine[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning], tick int) error {
	if tick != 0 {
		return nil
	}

	if pan == 0xa4 {
		return player.SetChannelPan(ch, s3mPanning.Surround)
	}

	return player.SetChannelPan(ch, s3mPanning.FromColumn(128)+2*s3mPanning.Panning(pan))
}

func (pan StereoPan) TraceData() string {
	return pan.String()
}
