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

// SampleData is the presentation of the core data of the sample
type baseSampleData struct {
	pos      int // in multichannel samples
	length   int // in multichannel samples
	channels int
}

type SampleData struct {
	baseSampleData
	byteOrder binary.ByteOrder
	data      []byte
}

func (*SampleData) CanSkipSamples() bool { return true }

// Channels returns the channel count from the sample data
func (s *SampleData) Channels() int {
	return s.channels
}

// Length returns the sample length from the sample data
func (s *SampleData) Length() int {
	return s.length
}

// Seek sets the current position in the sample data
func (s *SampleData) Seek(pos int) {
	s.pos = pos
}

// Tell returns the current position in the sample data
func (s *SampleData) Tell() int {
	return s.pos
}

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
		return &PCMReader[Sample8BitSigned]{
			SampleData: SampleData{
				baseSampleData: base,
				byteOrder:      binary.LittleEndian,
				data:           data,
			},
		}
	case SampleDataFormat8BitUnsigned:
		return &PCMReader[Sample8BitUnsigned]{
			SampleData: SampleData{
				baseSampleData: base,
				byteOrder:      binary.LittleEndian,
				data:           data,
			},
		}
	case SampleDataFormat16BitLESigned:
		return &PCMReader[Sample16BitSigned]{
			SampleData: SampleData{
				baseSampleData: base,
				byteOrder:      binary.LittleEndian,
				data:           data,
			},
		}
	case SampleDataFormat16BitLEUnsigned:
		return &PCMReader[Sample16BitUnsigned]{
			SampleData: SampleData{
				baseSampleData: base,
				byteOrder:      binary.LittleEndian,
				data:           data,
			},
		}
	case SampleDataFormat16BitBESigned:
		return &PCMReader[Sample16BitSigned]{
			SampleData: SampleData{
				baseSampleData: base,
				byteOrder:      binary.BigEndian,
				data:           data,
			},
		}
	case SampleDataFormat16BitBEUnsigned:
		return &PCMReader[Sample16BitUnsigned]{
			SampleData: SampleData{
				baseSampleData: base,
				byteOrder:      binary.BigEndian,
				data:           data,
			},
		}
	case SampleDataFormat32BitLEFloat:
		return &PCMReader[Sample32BitFloat]{
			SampleData: SampleData{
				baseSampleData: base,
				byteOrder:      binary.LittleEndian,
				data:           data,
			},
		}
	case SampleDataFormat32BitBEFloat:
		return &PCMReader[Sample32BitFloat]{
			SampleData: SampleData{
				baseSampleData: base,
				byteOrder:      binary.BigEndian,
				data:           data,
			},
		}
	case SampleDataFormat64BitLEFloat:
		return &PCMReader[Sample64BitFloat]{
			SampleData: SampleData{
				baseSampleData: base,
				byteOrder:      binary.LittleEndian,
				data:           data,
			},
		}
	case SampleDataFormat64BitBEFloat:
		return &PCMReader[Sample64BitFloat]{
			SampleData: SampleData{
				baseSampleData: base,
				byteOrder:      binary.BigEndian,
				data:           data,
			},
		}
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

func NewSampleFromBase64(channels int, format SampleDataFormat, data string) Sample {
	d, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		panic(err)
	}

	sb := getSampleBytes(format)
	length := len(d) / (sb * channels)

	return NewSample(d, length, channels, format)
}
