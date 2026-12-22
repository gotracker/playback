package pcm

import (
	"encoding/base64"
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

func (*NativeSampleData) CanSkipSamples() bool { return true }

func (s *NativeSampleData) Format() SampleDataFormat {
	return SampleDataFormat64BitLEFloat
}

func (s *NativeSampleData) Base64() string {
	if s.channels < 1 || s.channels > len(volume.StaticMatrix{}) || s.length <= 0 {
		return ""
	}

	frames := min(s.length, len(s.data))
	if s.packed != nil {
		frames = min(s.length, len(s.packed)/s.channels)
	}

	format := s.Format()
	encode, width := sampleEncoders[format], getSampleBytes(format)
	stride := s.channels * width
	data := make([]byte, frames*stride)
	for idx := range frames {
		frame := s.frame(idx)
		dst := data[idx*stride:]
		for lane := range min(frame.Channels, s.channels) {
			encode(dst, frame.StaticMatrix[lane])
			dst = dst[width:]
		}
	}

	return base64.StdEncoding.EncodeToString(data)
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
	if src == nil {
		return nil, ErrIndexOutOfRange
	}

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

		active := min(channels, max(0, frame.Channels))
		copy(packed[idx*channels:], frame.StaticMatrix[:active])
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
