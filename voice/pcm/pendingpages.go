package pcm

import (
	"slices"
	"sync"
)

type pendingPages struct {
	mu    sync.Mutex
	keys  []int
	head  int
	count int
}

func newPendingPages(pages int) pendingPages {
	return pendingPages{keys: make([]int, 2*(pages+1))}
}

func (pending *pendingPages) tryQueue(requests chan<- pageRequest, first int) {
	if !pending.mu.TryLock() {
		return
	}

	defer pending.mu.Unlock()

	tail := pending.head + pending.count
	if slices.Contains(pending.keys[pending.head:tail], first) {
		return
	}

	select {
	case requests <- pageRequest{first: first}:
		capacity := len(pending.keys) / 2
		if tail >= capacity {
			tail -= capacity
		}

		pending.keys[tail], pending.keys[tail+capacity] = first, first
		pending.count++
	default:
	}
}

func (pending *pendingPages) pop() {
	pending.mu.Lock()
	pending.head++
	if pending.head == len(pending.keys)/2 {
		pending.head = 0
	}

	pending.count--
	pending.mu.Unlock()
}
