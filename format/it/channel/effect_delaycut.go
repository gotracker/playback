package channel

import (
	"fmt"

	itPanning "github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

type DelayCut[TPeriod period.Period] DataEffect

func (effect DelayCut[TPeriod]) String() string {
	return fmt.Sprintf(":%02x", DataEffect(effect))
}

func (effect DelayCut[TPeriod]) TraceData() string { return effect.String() }

func (effect DelayCut[TPeriod]) startTick() int { return int(effect >> 4) }

func (effect DelayCut[TPeriod]) RowStart(ch index.Channel, player machine.Machine[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]) error {
	if start := effect.startTick(); start != 0 {
		return player.SetChannelNoteAction(ch, note.ActionDelay, start)
	}

	return nil
}

func (effect DelayCut[TPeriod]) Tick(ch index.Channel, player machine.Machine[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning], tick int) error {
	duration := int(effect & 0x0f)
	if control, ok := player.(interface {
		ApplyDelayCut(index.Channel, int, int) error
	}); ok {
		return control.ApplyDelayCut(ch, effect.startTick(), duration)
	}

	if duration != 0 && tick == effect.startTick()+duration {
		return player.ChannelStop(ch)
	}

	return nil
}
