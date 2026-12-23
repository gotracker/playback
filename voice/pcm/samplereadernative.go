package pcm

import "github.com/gotracker/playback/mixing/volume"

// SampleReaderNative is a native (pre-converted) PCM sample reader
type SampleReaderNative struct {
	NativeSampleData
}

// Read returns the next multichannel sample
func (s *SampleReaderNative) Read() (volume.Matrix, error) {
	frame, err := s.ReadFrame(s.pos)
	if err == nil {
		s.pos++
	}

	return frame, err
}

func (s *SampleReaderNative) ReadFrame(index int) (volume.Matrix, error) {
	if index < 0 || index >= s.length || (s.packed == nil && index >= len(s.data)) {
		return volume.Matrix{}, ErrIndexOutOfRange
	}

	return s.frame(index), nil
}
