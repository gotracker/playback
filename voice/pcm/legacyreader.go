package pcm

import (
	"sync"

	"github.com/gotracker/playback/mixing/volume"
)

type legacyReader struct{ sample Sample }

var legacyCursor sync.Mutex

func (r legacyReader) ReadFrame(index int) (volume.Matrix, error) {
	if index < 0 || index >= r.sample.Length() {
		return volume.Matrix{}, ErrIndexOutOfRange
	}

	legacyCursor.Lock()
	defer legacyCursor.Unlock()
	defer r.sample.Seek(r.sample.Tell())
	r.sample.Seek(index)
	return r.sample.Read()
}
