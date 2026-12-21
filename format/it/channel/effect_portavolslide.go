package channel

import (
	"fmt"

	"github.com/gotracker/playback"
	itPanning "github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

// PortaVolumeSlide defines a portamento-to-note combined with a volume slide effect
type PortaVolumeSlide[TPeriod period.Period] struct { // 'L'
	playback.CombinedEffect[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]
	param DataEffect
}

// NewPortaVolumeSlide creates a new PortaVolumeSlide object
func NewPortaVolumeSlide[TPeriod period.Period](mem *Memory, cd Command, val DataEffect) PortaVolumeSlide[TPeriod] {
	pvs := PortaVolumeSlide[TPeriod]{param: val}
	vs := volumeSlideFactory[TPeriod](mem, cd, val)
	pvs.Effects = append(pvs.Effects, vs, combinedPorta[TPeriod]{})
	return pvs
}

type combinedPorta[TPeriod period.Period] struct {
	PortaToNote[TPeriod]
}

func (e combinedPorta[TPeriod]) Tick(ch index.Channel, m machine.Machine[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning], tick int) error {
	mem, err := machine.GetChannelMemory[*Memory](m, ch)
	if err != nil || tick == 0 {
		return err
	}

	speed := mem.PortaToNote(0)
	if special, ok := m.(interface{ ITZeroSpeedPorta(index.Channel) error }); ok && speed == 0 && !mem.Shared.LegacyCombinedPorta {
		return special.ITZeroSpeedPorta(ch)
	}

	return m.DoChannelPortaToNote(ch, period.Delta(speed)*4)
}

func (e PortaVolumeSlide[TPeriod]) String() string {
	return fmt.Sprintf("L%0.2x", e.param)
}

func (e PortaVolumeSlide[TPeriod]) TraceData() string {
	return e.String()
}
