package tremor

// Tremor is the storage object for the tremor values
type Tremor struct {
	off  bool
	tick int
}

// IsActive returns the on-state of the tremor object
func (t *Tremor) IsActive() bool {
	return !t.off
}

// Advance updates the tremor counter and resets it to a value if it triggers
func (t *Tremor) Advance() int {
	t.tick++
	return t.tick
}

func (t *Tremor) FT2Instrument() {
	t.tick = -1
	t.off = false
}

func (t *Tremor) FT2(first bool, on, off int) bool {
	if first {
		if t.tick == 0 {
			t.off = true
		}
		return !t.off
	}

	if t.tick > 1 {
		t.tick--
	} else if t.tick <= 0 || t.off {
		t.off, t.tick = false, on
	} else {
		t.off, t.tick = true, off
	}

	return !t.off
}

func (t *Tremor) Cycle(on, off int) bool {
	if t.tick >= on+off {
		t.tick = 0
	}

	t.off = t.tick >= on
	t.tick++
	return !t.off
}

// ToggleAndReset toggles the on-state of the tremor object and resets the counter to 0
func (t *Tremor) ToggleAndReset() {
	t.off = !t.off
	t.tick = 0
}

// Reset resets the tremor to zeroes
func (t *Tremor) Reset() {
	t.tick = 0
	t.off = false
}
