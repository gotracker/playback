package pcm

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"math"

	"github.com/gotracker/playback/mixing/volume"
)

// Sample is the interface to a sample
type Sample interface {
	SampleReader
	Channels() int
	Format() SampleDataFormat
	Length() int
	Seek(pos int)
	Tell() int
	Base64() string
}

type SampleData struct {
	baseSampleData
	byteOrder binary.ByteOrder
	data      []byte
}

func (*SampleData) CanSkipSamples() bool { return true }

func (s *SampleData) Base64() string {
	return base64.StdEncoding.EncodeToString(s.data)
}

// NewSample constructs a sampler that can handle the requested sampler format
func NewSample(data []byte, length int, channels int, format SampleDataFormat) Sample {
	base := baseSampleData{
		length:   length,
		channels: channels,
	}

	switch format {
	case SampleDataFormat8BitSigned:
		return newPCMReader[Sample8BitSigned](base, data, binary.LittleEndian)
	case SampleDataFormat8BitUnsigned:
		return newPCMReader[Sample8BitUnsigned](base, data, binary.LittleEndian)
	case SampleDataFormat16BitLESigned:
		return newPCMReader[Sample16BitSigned](base, data, binary.LittleEndian)
	case SampleDataFormat16BitLEUnsigned:
		return newPCMReader[Sample16BitUnsigned](base, data, binary.LittleEndian)
	case SampleDataFormat16BitBESigned:
		return newPCMReader[Sample16BitSigned](base, data, binary.BigEndian)
	case SampleDataFormat16BitBEUnsigned:
		return newPCMReader[Sample16BitUnsigned](base, data, binary.BigEndian)
	case SampleDataFormat32BitLEFloat:
		return newPCMReader[Sample32BitFloat](base, data, binary.LittleEndian)
	case SampleDataFormat32BitBEFloat:
		return newPCMReader[Sample32BitFloat](base, data, binary.BigEndian)
	case SampleDataFormat64BitLEFloat:
		return newPCMReader[Sample64BitFloat](base, data, binary.LittleEndian)
	case SampleDataFormat64BitBEFloat:
		return newPCMReader[Sample64BitFloat](base, data, binary.BigEndian)
	default:
		panic("unhandled sampler type")
	}
}

func ConvertTo(from Sample, format SampleDataFormat) (Sample, error) {
	if int(format) >= len(sampleEncoders) || sampleEncoders[format] == nil {
		return nil, errors.New("unhandled format type")
	}

	if from == nil {
		return nil, errors.New("missing PCM source")
	}

	length, channels := from.Length(), from.Channels()
	width := getSampleBytes(format)
	if channels < 1 || channels > len(volume.StaticMatrix{}) || length < 0 || length > math.MaxInt/channels/width {
		return nil, ErrIndexOutOfRange
	}

	encode := sampleEncoders[format]
	data := make([]byte, length*channels*width)
	dst := data
	reader := NewFrameReader(from)
	for index := range length {
		frame, err := reader.ReadFrame(index)
		if err != nil {
			return nil, err
		}

		for lane := range channels {
			var value volume.Volume
			if lane < frame.Channels {
				value = frame.Get(lane)
			}

			encode(dst[:width], value)
			dst = dst[width:]
		}
	}

	return NewSample(data, length, channels, format), nil
}

func DecodeBase64(channels int, format SampleDataFormat, data string) (Sample, error) {
	if channels < 1 || channels > len(volume.StaticMatrix{}) || format > SampleDataFormat64BitBEFloat {
		return nil, errors.New("invalid PCM channel count or format")
	}

	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return nil, err
	}

	stride := getSampleBytes(format) * channels
	if len(raw)%stride != 0 {
		return nil, errors.New("incomplete PCM frame")
	}

	return NewSample(raw, len(raw)/stride, channels, format), nil
}

func NewSampleFromBase64(channels int, format SampleDataFormat, data string) Sample {
	sample, err := DecodeBase64(channels, format, data)
	if err != nil {
		panic(err)
	}

	return sample
}
