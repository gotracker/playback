package pcm

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"math"

	"github.com/gotracker/playback/mixing/volume"
)

var (
	// ErrIndexOutOfRange is for when a slice is iterated with an index that's out of the range
	ErrIndexOutOfRange = errors.New("index out of range")
)

type NativeSampleData struct {
	baseSampleData
	data   []volume.Matrix
	packed []volume.Volume
}

// SampleReaderNative is a native (pre-converted) PCM sample reader
type SampleReaderNative struct {
	NativeSampleData
}

func (*NativeSampleData) CanSkipSamples() bool { return true }

// Channels returns the channel count from the sample data
func (s *NativeSampleData) Channels() int {
	return s.channels
}

// Length returns the sample length from the sample data
func (s *NativeSampleData) Length() int {
	return s.length
}

// Seek sets the current position in the sample data
func (s *NativeSampleData) Seek(pos int) {
	s.pos = pos
}

// Tell returns the current position in the sample data
func (s *NativeSampleData) Tell() int {
	return s.pos
}

// Read returns the next multichannel sample
func (s *SampleReaderNative) Read() (volume.Matrix, error) {
	if s.pos < 0 {
		s.pos = 0
	}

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

func (s *NativeSampleData) Format() SampleDataFormat {
	return SampleDataFormat64BitLEFloat
}

func (s *NativeSampleData) Base64() string {
	var src bytes.Buffer
	frames := len(s.data)
	if s.packed != nil {
		frames = s.length
	}
	for idx := range frames {
		frame := s.frame(idx)
		for _, sample := range frame.StaticMatrix[:s.channels] {
			binary.Write(&src, binary.LittleEndian, math.Float64bits(float64(sample)))
		}
	}

	return base64.StdEncoding.EncodeToString(src.Bytes())
}

func (s *NativeSampleData) frame(idx int) volume.Matrix {
	if s.packed == nil {
		return s.data[idx]
	}

	offset := idx * s.channels
	var frame volume.Matrix
	frame.Assign(s.channels, s.packed[offset:offset+s.channels])
	return frame
}

func DecodeNative(src Sample) (Sample, error) {
	length, channels := src.Length(), src.Channels()
	if channels < 1 || channels > len(volume.StaticMatrix{}) || length < 0 || length > math.MaxInt/channels {
		return nil, ErrIndexOutOfRange
	}

	packed := make([]volume.Volume, length*channels)
	reader := NewFrameReader(src)
	for idx := range length {
		frame, err := reader.ReadFrame(idx)
		if err != nil {
			return nil, err
		}

		copy(packed[idx*channels:], frame.StaticMatrix[:channels])
	}

	return &SampleReaderNative{NativeSampleData{
		baseSampleData: baseSampleData{length: length, channels: channels},
		packed:         packed,
	}}, nil
}

func NewSampleNative(data []volume.Matrix, length int, channels int) Sample {
	return &SampleReaderNative{
		NativeSampleData: NativeSampleData{
			baseSampleData: baseSampleData{
				length:   length,
				channels: channels,
			},
			data: data,
		},
	}
}
