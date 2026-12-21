package channel

import (
	"fmt"

	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

// RetrigVolumeSlide defines a retriggering volume slide effect
type RetrigVolumeSlide ChannelCommand // 'Q'

func (e RetrigVolumeSlide) String() string {
	return fmt.Sprintf("Q%0.2x", DataEffect(e))
}

func (e RetrigVolumeSlide) Tick(ch index.Channel, m machine.Machine[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning], tick int) error {
	mem, err := machine.GetChannelMemory[*Memory](m, ch)
	if err != nil {
		return err
	}

	count := mem.retrigCount
	mem.retrigCount++
	if count == 0 || count%max(1, uint8(e&0xf)) != 0 {
		return nil
	}

	mem.retrigCount = 1
	attack := false
	if mem.Shared != nil {
		inst, err := m.GetChannelInstrument(ch)
		if err != nil {
			return err
		}

		if inst != nil {
			patch, fm := inst.Inst.(*instrument.OPL2)
			attack = fm && (mem.Shared.OPLRealRetrig || patch.RhythmBit != 0)
		}
	}

	return m.DoChannelRetrigger(ch, uint8(e>>4), attack)
}

func (e RetrigVolumeSlide) TraceData() string {
	return e.String()
}
