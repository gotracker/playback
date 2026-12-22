package pcm

import (
	"encoding/binary"

	"github.com/gotracker/playback/mixing/volume"
)

type SampleType interface {
	~int8 | ~uint8 | ~int16 | ~uint16 | ~float32 | ~float64
}

type PCMReader[TConverter SampleConverter] struct {
	SampleData
	cnv TConverter
}

func newPCMReader[TConverter SampleConverter](base baseSampleData, data []byte, order binary.ByteOrder) *PCMReader[TConverter] {
	end := 0
	if base.channels > 0 && base.channels <= len(volume.StaticMatrix{}) && base.length > 0 {
		var converter TConverter
		stride := base.channels * converter.Size()
		end = min(base.length, len(data)/stride) * stride
	}

	return &PCMReader[TConverter]{SampleData: SampleData{
		baseSampleData: base,
		byteOrder:      order,
		data:           data[:end:end],
	}}
}

func (s *PCMReader[TConverter]) Read() (volume.Matrix, error) {
	frame, err := s.ReadFrame(s.pos)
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
