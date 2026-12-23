package pcm

import (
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

func newPackedSample(length, channels int) *SampleReaderNative {
	return &SampleReaderNative{NativeSampleData{
		baseSampleData: baseSampleData{length: length, channels: channels},
		packed:         make([]volume.Volume, length*channels),
	}}
}

func DecodePlanarStereo(data []byte, frames, width int, format SampleDataFormat) (Sample, error) {
	if format > SampleDataFormat16BitBESigned || width != getSampleBytes(format) || frames < 0 || frames > len(data)/(2*width) {
		return nil, ErrIndexOutOfRange
	}

	result := newPackedSample(frames, 2)
	plane := frames * width
	left, right := data[:plane], data[plane:2*plane]
	if width == 1 {
		var mask byte
		if format == SampleDataFormat8BitUnsigned {
			mask = 0x80
		}

		for index := range frames {
			result.packed[2*index] = Sample8BitSigned{}.volume(int8(left[index] ^ mask))
			result.packed[2*index+1] = Sample8BitSigned{}.volume(int8(right[index] ^ mask))
		}

		return result, nil
	}

	var order binary.ByteOrder = binary.LittleEndian
	if format == SampleDataFormat16BitBESigned || format == SampleDataFormat16BitBEUnsigned {
		order = binary.BigEndian
	}

	var mask uint16
	if format == SampleDataFormat16BitLEUnsigned || format == SampleDataFormat16BitBEUnsigned {
		mask = 0x8000
	}

	for offset := 0; offset < plane; offset += 2 {
		result.packed[offset] = Sample16BitSigned{}.volume(int16(order.Uint16(left[offset:]) ^ mask))
		result.packed[offset+1] = Sample16BitSigned{}.volume(int16(order.Uint16(right[offset:]) ^ mask))
	}

	return result, nil
}

func DecodeNative(src Sample) (Sample, error) {
	if src == nil {
		return nil, ErrIndexOutOfRange
	}

	length, channels := src.Length(), src.Channels()
	if channels < 1 || channels > len(volume.StaticMatrix{}) || length < 0 || length > math.MaxInt/channels {
		return nil, ErrIndexOutOfRange
	}

	result := newPackedSample(length, channels)
	reader := NewFrameReader(src)
	for idx := range length {
		frame, err := reader.ReadFrame(idx)
		if err != nil {
			return nil, err
		}

		active := min(channels, max(0, frame.Channels))
		copy(result.packed[idx*channels:], frame.StaticMatrix[:active])
	}

	return result, nil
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
