package pcm

import (
	"sync"

	"github.com/gotracker/playback/mixing/volume"
)

// SampleReader is a reader interface that can return a whole multichannel sample at the current position
type SampleReader interface {
	Read() (volume.Matrix, error)
}

type FrameReader interface {
	ReadFrame(index int) (volume.Matrix, error)
}

type FrameReaderFactory interface {
	NewFrameReader() FrameReader
}

func NewFrameReader(sample Sample) FrameReader {
	if sample == nil {
		return nil
	}

	if factory, ok := sample.(FrameReaderFactory); ok {
		if reader := factory.NewFrameReader(); reader != nil {
			return reader
		}
	}

	if reader, ok := sample.(FrameReader); ok {
		return reader
	}

	return legacyReader{sample}
}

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

func (s *SampleData) readFrame(index int, converter SampleConverter) (volume.Matrix, error) {
	bps := converter.Size()
	if index < 0 || index >= s.length || s.channels < 1 || s.channels > len(volume.StaticMatrix{}) || bps <= 0 || index >= len(s.data)/bps/s.channels {
		return volume.Matrix{}, ErrIndexOutOfRange
	}

	actualPos := int64(index * s.channels * bps)

	out := volume.Matrix{
		Channels: s.channels,
	}
	for c := 0; c < s.channels; c++ {
		v, err := converter.ReadAt(s, actualPos)
		if err != nil {
			return volume.Matrix{}, err
		}

		out.StaticMatrix[c] = v
		actualPos += int64(bps)
	}

	return out, nil
}
