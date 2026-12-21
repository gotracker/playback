package channel

import (
	"fmt"

	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	s3mPeriod "github.com/gotracker/playback/format/s3m/period"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

// SetFinetune defines a mod-style set finetune effect
type SetFinetune ChannelCommand // 'S2x'

func (e SetFinetune) String() string {
	return fmt.Sprintf("S%0.2x", DataEffect(e))
}

func (e SetFinetune) Tick(ch index.Channel, m machine.Machine[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning], tick int) error {
	if tick != 0 {
		return nil
	}

	return m.SetChannelSampleRate(ch, s3mPeriod.CalcFinetuneC4SampleRate(uint8(e&15)))
}

func (e SetFinetune) TraceData() string {
	return e.String()
}
