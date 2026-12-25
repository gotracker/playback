package channel

import (
	"fmt"

	itPanning "github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

type ParameterControl[TPeriod period.Period] struct {
	Slot      uint8
	Smooth    bool
	Parameter uint16
	Value     uint16
}

func (control ParameterControl[TPeriod]) String() string {
	name := "PC "
	if control.Smooth {
		name = "PCS"
	}

	return fmt.Sprintf("%s %02X %03d %03d",
		name,
		control.Slot,
		control.Parameter,
		control.Value)
}

func (control ParameterControl[TPeriod]) TraceData() string { return control.String() }

func (control ParameterControl[TPeriod]) Tick(ch index.Channel, player machine.Machine[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning], tick int) error {
	if !control.Smooth && player.GetPosition().Tick != 0 {
		return nil
	}

	if target, ok := player.(interface {
		ApplyParameterControl(index.Channel, uint32, int, float32, bool) error
	}); ok {
		return target.ApplyParameterControl(ch, uint32(control.Slot), int(control.Parameter), float32(control.Value)/999, control.Smooth)
	}

	return fmt.Errorf("MPTM: parameter control unavailable on channel %d", ch)
}
