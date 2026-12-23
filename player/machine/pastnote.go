package machine

import (
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/voice"
)

type noteIdentity struct {
	instrument, sample int
	key                note.Semitone
}

func (current noteIdentity) matches(next noteIdentity, check instrument.DuplicateCheck) bool {
	if current.instrument == 0 || current.instrument != next.instrument {
		return false
	}

	switch check {
	case instrument.DuplicateNote:
		return current.key == next.key
	case instrument.DuplicateSample:
		return current.sample == next.sample
	case instrument.DuplicateInstrument:
		return true
	}

	return false
}

type pastNoteList struct {
	first, last *pastNote
}

type pastNote struct {
	playing    noteIdentity
	reusable   voice.Voice
	slot       int
	pluginSlot uint32
	reverb     bool
	owner      *pastNoteList
	prev, next *pastNote
	onStop     func()
}

func newPastNotes(size int) []pastNote {
	notes := make([]pastNote, size)
	for slot := range notes {
		notes[slot].slot = slot
		notes[slot].onStop = notes[slot].detach
	}

	return notes
}

func (list *pastNoteList) append(entry *pastNote) {
	entry.owner, entry.prev = list, list.last
	if list.last == nil {
		list.first = entry
	} else {
		list.last.next = entry
	}

	list.last = entry
}

func (entry *pastNote) detach() {
	if entry.prev == nil {
		entry.owner.first = entry.next
	} else {
		entry.prev.next = entry.next
	}

	if entry.next == nil {
		entry.owner.last = entry.prev
	} else {
		entry.next.prev = entry.prev
	}

	entry.owner, entry.prev, entry.next = nil, nil, nil
}
