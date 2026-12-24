package channel

import (
	"fmt"

	itPanning "github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

type sampleDirection[TPeriod period.Period] DataEffect

func (effect sampleDirection[TPeriod]) String() string {
	return fmt.Sprintf("S%02x", DataEffect(effect))
}

func (effect sampleDirection[TPeriod]) TraceData() string { return effect.String() }

func (effect sampleDirection[TPeriod]) Tick(ch index.Channel, player machine.Machine[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning], tick int) error {
	if tick != 0 {
		return nil
	}

	if control, ok := player.(interface {
		SetChannelReverse(index.Channel, bool, bool) error
	}); ok {
		return control.SetChannelReverse(ch, effect == 0x9f, false)
	}

	return nil
}
