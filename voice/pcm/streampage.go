package pcm

import (
	"sync"
	"sync/atomic"

	"github.com/gotracker/playback/mixing/volume"
)

type streamPage struct {
	mu     sync.RWMutex
	first  atomic.Int64
	frames []volume.Matrix
}

func (page *streamPage) replace(first int, frames []volume.Matrix) []volume.Matrix {
	page.mu.Lock()
	spare := page.frames
	page.frames = frames
	page.first.Store(int64(first))
	page.mu.Unlock()
	return spare
}

func (page *streamPage) read(first, offset int) (volume.Matrix, bool) {
	if page == nil || !page.mu.TryRLock() {
		return volume.Matrix{}, false
	}

	defer page.mu.RUnlock()
	if page.first.Load() != int64(first) {
		return volume.Matrix{}, false
	}

	return page.frames[offset], true
}
