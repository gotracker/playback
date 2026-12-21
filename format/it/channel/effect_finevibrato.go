package channel

import (
	"fmt"

	itPanning "github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

// FineVibrato defines an fine vibrato effect
type FineVibrato[TPeriod period.Period] DataEffect // 'U'

func (e FineVibrato[TPeriod]) String() string {
	return fmt.Sprintf("U%0.2x", DataEffect(e))
}

func (e FineVibrato[TPeriod]) Tick(ch index.Channel, m machine.Machine[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning], tick int) error {
	return vibratoTick(ch, m, tick, DataEffect(e), true)
}

func (e FineVibrato[TPeriod]) TraceData() string {
	return e.String()
}
