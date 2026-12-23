package machine

import (
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/voice"
)

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) addPastNote(m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning], pn voice.Voice) {
	if len(m.virtualOutputs) == 0 {
		pn.Stop()
		return
	}

	c.playPastNote(m, m.selectPastNote(), pn)
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) rampPastNote(m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) {
	source, ok := c.cv.(interface {
		CloneBackground(voice.Voice) voice.Voice
		CanCutRamp() bool
	})
	if !ok || c.volumeGated || !source.CanCutRamp() {
		return
	}

	for slot := range m.virtualOutputs {
		output := &m.virtualOutputs[slot]
		if current := output.GetVoice(); current != nil && !current.IsDone() || output.TailFrames() > 0 {
			continue
		}

		entry := &m.pastNotes[slot]
		output.StopVoice()
		entry.reusable = source.CloneBackground(entry.reusable)
		if cut, ok := entry.reusable.(interface{ BeginCutRamp() bool }); ok && cut.BeginCutRamp() {
			c.playPastNote(m, entry, entry.reusable)
		} else {
			entry.reusable.Stop()
		}

		return
	}
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) selectPastNote() *pastNote {
	var lowest int
	var quietest volume.Volume
	draining := -1
	stealing := true
	for slot := range m.virtualOutputs {
		output := &m.virtualOutputs[slot]
		current := output.GetVoice()
		if current == nil || current.IsDone() {
			if output.TailFrames() > 0 {
				if draining < 0 || output.TailFrames() < m.virtualOutputs[draining].TailFrames() {
					draining = slot
				}

				continue
			}

			stealing = false
			lowest = slot
			break
		}

		gain := volume.Volume(1)
		if amp, ok := current.(interface{ GetFinalVolume() volume.Volume }); ok {
			gain = amp.GetFinalVolume()
		}

		if slot == 0 || gain < quietest {
			lowest, quietest = slot, gain
		}
	}

	if stealing {
		if draining >= 0 {
			lowest = draining
		}

		m.voiceSteals++
	}

	return &m.pastNotes[lowest]
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) playPastNote(m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning], entry *pastNote, past voice.Voice) {
	switch c.nna {
	case note.ActionRelease:
		past.Release()
	case note.ActionFadeout:
		past.Fadeout()
	case note.ActionRetrigger:
		past.Release()
		past.Attack()
	}

	m.virtualOutputs[entry.slot].StartVoice(past, entry.onStop)
	if m.rack != nil {
		m.rack.assignment[len(m.actualOutputs)+entry.slot] = c.card
	}

	entry.playing = c.playing
	entry.pluginSlot = c.pluginSlot
	entry.reverb = c.reverb
	c.pastNotes.append(entry)
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) prepareNewVoice(m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning], slot int, inst *instrument.Instrument[TPeriod, TMixingVolume, TVolume, TPanning]) {
	var next noteIdentity
	if m.ticker.mode == LoopIT && inst != nil && inst.Static.ID != nil {
		id, sample := inst.Static.ID.GetIndexAndSample()
		next = noteIdentity{instrument: id + 1, sample: sample, key: c.prev.Semitone}
		if next.instrument == c.playing.instrument && !c.cv.IsDone() {
			if source, ok := c.cv.(interface{ PrepareEnvelopeCarry() }); ok {
				source.PrepareEnvelopeCarry()
			}
		}

		if inst.Static.DuplicateCheck != instrument.DuplicateOff {
			c.checkDuplicates(m, next, inst.Static.DuplicateCheck, inst.Static.DuplicateAction)
		}
	}

	c.startPastNote(m, slot)
	c.playing = next
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) checkDuplicates(m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning], next noteIdentity, check instrument.DuplicateCheck, action note.Action) {
	apply := func(current voice.Voice) {
		switch action {
		case note.ActionCut:
			current.Stop()
		case note.ActionRelease:
			current.Release()
		case note.ActionFadeout:
			current.Fadeout()
		}
	}

	if c.playing.matches(next, check) && !c.cv.IsDone() {
		apply(c.cv)
	}

	for entry := c.pastNotes.first; entry != nil; {
		following := entry.next
		if entry.playing.matches(next, check) {
			output := &m.virtualOutputs[entry.slot]
			if action == note.ActionCut {
				output.StopVoice()
			} else if current := output.GetVoice(); current != nil {
				apply(current)
			}
		}

		entry = following
	}
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) doPastNoteAction(m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning], na note.Action) {
	if na == note.ActionCut {
		for c.pastNotes.last != nil {
			m.virtualOutputs[c.pastNotes.last.slot].StopVoice()
		}

		return
	}

	for entry := c.pastNotes.first; entry != nil; entry = entry.next {
		slot := entry.slot
		v := m.virtualOutputs[slot].GetVoice()
		if v == nil {
			continue
		}

		switch na {
		case note.ActionRelease:
			v.Release()
		case note.ActionFadeout:
			v.Fadeout()
		case note.ActionRetrigger:
			v.Release()
			m.virtualOutputs[slot].BeginNote()
			v.Attack()

		case note.ActionContinue:
			fallthrough
		default:
			// nothing
		}
	}
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) updatePastNotes(m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) {
	for entry := c.pastNotes.last; entry != nil; {
		previous := entry.prev
		rc := &m.virtualOutputs[entry.slot]
		if current := rc.GetVoice(); current == nil {
			entry.detach()
		} else if current.IsDone() {
			rc.StopVoice()
		}

		entry = previous
	}
}
