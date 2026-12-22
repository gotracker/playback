package sampling

import (
	"encoding/binary"
	"io"
	"math"

	"github.com/gotracker/playback/mixing/volume"
)

const (
	//cSample32BitFloatVolumeCoeff = volume.Volume(1)
	cSample32BitFloatBytes = 4
)

// Sample32BitFloat is a 32-bit floating-point sample
type Sample32BitFloat struct {
	byteOrder binary.ByteOrder
}

// Size returns the size of the sample in bytes
func (Sample32BitFloat) Size() int {
	return cSample32BitFloatBytes
}

func (Sample32BitFloat) fromVolume(value volume.Volume) uint32 {
	return math.Float32bits(float32(value.WithOverflowProtection()))
}

func (s Sample32BitFloat) EncodeSample(value volume.Volume) [8]byte {
	return packSample(s.byteOrder, uint64(s.fromVolume(value)), s.Size())
}

// ReadAt reads a value from the reader provided in the byte order provided
func (s Sample32BitFloat) ReadAt(data []byte, ofs int64) (volume.Volume, error) {
	sample := sampleAt(data, ofs, s.Size())
	if sample == nil {
		return 0, io.EOF
	}

	v := math.Float32frombits(s.byteOrder.Uint32(sample))
	return volume.Volume(v), nil
}

// WriteAt writes a value to the slice provided in the byte order provided
func (s Sample32BitFloat) WriteAt(data []byte, ofs int64, v volume.Volume) error {
	sample := sampleAt(data, ofs, s.Size())
	if sample == nil {
		return io.EOF
	}

	s.byteOrder.PutUint32(sample, s.fromVolume(v))
	return nil
}

// Write writes a value to the Writer provided in the byte order provided
func (s Sample32BitFloat) Write(out io.Writer, v volume.Volume) error {
	return binary.Write(out, s.byteOrder, s.fromVolume(v))
}
