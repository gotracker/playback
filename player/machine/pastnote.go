package machine

type pastNoteList struct {
	first, last *pastNote
}

type pastNote struct {
	slot       int
	pluginSlot uint32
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
