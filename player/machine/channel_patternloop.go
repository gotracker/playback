package machine

import "github.com/gotracker/playback/index"

type PatternLoopMode uint8

const (
	LoopDefault PatternLoopMode = iota
	LoopIT
	LoopST3
	LoopFT2
	LoopMOD
)

type patternLoop struct {
	start     index.Row
	remaining int
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) loopState(ch index.Channel) *patternLoop {
	if m.ticker.mode == LoopST3 {
		return &m.sharedLoop
	}

	return &m.channels[ch].patternLoop
}

func (t *ticker) queueLoop(target index.Row) {
	t.next.loop.Set(target)
	switch t.mode {
	case LoopIT:
		t.next.order.Reset()
	case LoopFT2:
		t.patternStart = target
		if pending, ok := t.next.row.Get(); ok && pending.breakOrder {
			pending.row = target
			t.next.row.Set(pending)
		}
	}
}
