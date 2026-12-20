package pcm

import "github.com/gotracker/playback/mixing/volume"

type SampleType interface {
	~int8 | ~uint8 | ~int16 | ~uint16 | ~float32 | ~float64
}

type PCMReader[TConverter SampleConverter] struct {
	SampleData
	cnv TConverter
}

func (s *PCMReader[TConverter]) Read() (volume.Matrix, error) {
	frame, err := s.ReadFrame(max(0, s.pos))
	if err == nil {
		s.pos++
	}

	return frame, err
}

func (s *PCMReader[TConverter]) ReadFrame(index int) (volume.Matrix, error) {
	return s.readFrame(index, s.cnv)
}

func (s *PCMReader[TConverter]) Format() SampleDataFormat {
	return s.cnv.Format(&s.SampleData)
}
