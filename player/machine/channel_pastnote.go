package machine

import (
	"slices"

	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/voice"
)

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) addPastNote(m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning], pn voice.Voice) {
	if len(m.virtualOutputs) == 0 {
		pn.Stop()
		return
	}

	var lowest index.Channel
	var quietest volume.Volume
	stealing := true
	for slot := range m.virtualOutputs {
		current := m.virtualOutputs[slot].GetVoice()
		if current == nil || current.IsDone() {
			stealing = false
			lowest = index.Channel(slot)
			break
		}

		gain := volume.Volume(1)
		if amp, ok := current.(interface{ GetFinalVolume() volume.Volume }); ok {
			gain = amp.GetFinalVolume()
		}

		if slot == 0 || gain < quietest {
			lowest, quietest = index.Channel(slot), gain
		}
	}

	if stealing {
		m.voiceSteals++
	}

	rc := &m.virtualOutputs[lowest]

	rc.StartVoice(pn, func() {
		c.removePastNote(lowest)
	})
	c.pastNotes = append(c.pastNotes, lowest)
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) removePastNote(ch index.Channel) {
	c.pastNotes = slices.DeleteFunc(c.pastNotes, func(i index.Channel) bool {
		return i == ch
	})
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) doPastNoteAction(m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning], na note.Action) {
	if na == note.ActionCut {
		for idx := len(c.pastNotes) - 1; idx >= 0; idx-- {
			m.virtualOutputs[c.pastNotes[idx]].StopVoice()
		}

		c.pastNotes = c.pastNotes[:0]
		return
	}

	for _, slot := range c.pastNotes {
		v := m.virtualOutputs[slot].GetVoice()
		if v == nil {
			continue
		}

		switch na {
		case note.ActionRelease:
			v.Release()
		case note.ActionFadeout:
			v.Release()
			v.Fadeout()
		case note.ActionRetrigger:
			v.Release()
			v.Attack()

		case note.ActionContinue:
			fallthrough
		default:
			// nothing
		}
	}
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) updatePastNotes(m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) {
	for idx := len(c.pastNotes) - 1; idx >= 0; idx-- {
		rc := &m.virtualOutputs[c.pastNotes[idx]]
		if current := rc.GetVoice(); current == nil {
			c.pastNotes = slices.Delete(c.pastNotes, idx, idx+1)
		} else if current.IsDone() {
			rc.StopVoice()
		}
	}
}
