package channel

import (
	"fmt"

	xmPanning "github.com/gotracker/playback/format/xm/panning"
	xmPeriod "github.com/gotracker/playback/format/xm/period"
	xmSystem "github.com/gotracker/playback/format/xm/system"
	xmVolume "github.com/gotracker/playback/format/xm/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

// SetFinetune defines a mod-style set finetune effect
type SetFinetune[TPeriod period.Period] DataEffect // 'E5x'

func (e SetFinetune[TPeriod]) String() string {
	return fmt.Sprintf("E%0.2x", DataEffect(e))
}

func (e SetFinetune[TPeriod]) Tick(ch index.Channel, m machine.Machine[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning], tick int) error {
	if tick != 0 {
		return nil
	}

	inst, err := m.GetChannelInstrument(ch)
	if err != nil || inst == nil {
		return err
	}

	ft := (note.Finetune(e&15) - 8) * 16
	if _, ok := inst.Static.PC.(xmPeriod.FT2[TPeriod]); ok {
		if tuned, ok := m.(interface {
			SetChannelFinetune(index.Channel, note.Finetune) error
		}); ok {
			return tuned.SetChannelFinetune(ch, ft)
		}
	}

	root := note.Semitone(xmSystem.C4Note + inst.Static.RelativeNoteNumber)
	return m.SetChannelSampleRate(ch, xmPeriod.CalcFinetuneC4SampleRate(xmSystem.DefaultC4SampleRate, root, ft))
}

func (e SetFinetune[TPeriod]) TraceData() string {
	return e.String()
}
