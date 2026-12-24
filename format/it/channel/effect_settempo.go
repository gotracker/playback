package channel

import (
	"fmt"

	itPanning "github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/song"
)

// SetTempo defines a set tempo effect
type SetTempo[TPeriod period.Period] DataEffect // 'T'

func (e SetTempo[TPeriod]) String() string {
	return fmt.Sprintf("T%0.2x", DataEffect(e))
}

func (e SetTempo[TPeriod]) Tick(ch index.Channel, m machine.Machine[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning], tick int) error {
	mem, err := machine.GetChannelMemory[*Memory](m, ch)
	if err != nil {
		return err
	}

	param, extended := machine.ExtendedParameter(m, ch, int(e), 1)
	if extended {
		param = min(max(param, 32), song.MaxExtendedBPM)
	} else if mem.Shared != nil && mem.Shared.NoTempoSlides && param < 0x20 {
		return nil
	}

	param = mem.tempo.Coalesce(param)
	if param >= 0x20 {
		if tick == 0 {
			return m.SetBPM(param)
		}
	} else if tick != 0 && param&0xf != 0 {
		delta := param & 0xf
		if param < 0x10 {
			delta = -delta
		}

		return m.SlideBPM(delta)
	}

	return nil
}

func (e SetTempo[TPeriod]) TraceData() string {
	return e.String()
}
