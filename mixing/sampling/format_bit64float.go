package sampling

import (
	"encoding/binary"
	"io"
	"math"

	"github.com/gotracker/playback/mixing/volume"
)

const (
	//cSample64BitFloatVolumeCoeff = volume.Volume(1)
	cSample64BitFloatBytes = 8
)

// Sample64BitFloat is a 64-bit floating-point sample
type Sample64BitFloat struct {
	byteOrder binary.ByteOrder
}

// Size returns the size of the sample in bytes
func (Sample64BitFloat) Size() int {
	return cSample64BitFloatBytes
}

func (Sample64BitFloat) fromVolume(value volume.Volume) uint64 {
	return math.Float64bits(value.WithOverflowProtection())
}

func (s Sample64BitFloat) EncodeSample(value volume.Volume) [8]byte {
	return packSample(s.byteOrder, s.fromVolume(value), s.Size())
}

// ReadAt reads a value from the reader provided in the byte order provided
func (s Sample64BitFloat) ReadAt(data []byte, ofs int64) (volume.Volume, error) {
	sample := sampleAt(data, ofs, s.Size())
	if sample == nil {
		return 0, io.EOF
	}

	f := math.Float64frombits(s.byteOrder.Uint64(sample))
	return volume.Volume(f), nil
}

// WriteAt writes a value to the slice provided in the byte order provided
func (s Sample64BitFloat) WriteAt(data []byte, ofs int64, v volume.Volume) error {
	sample := sampleAt(data, ofs, s.Size())
	if sample == nil {
		return io.EOF
	}

	s.byteOrder.PutUint64(sample, s.fromVolume(v))
	return nil
}

// Write writes a value to the Writer provided in the byte order provided
func (s Sample64BitFloat) Write(out io.Writer, v volume.Volume) error {
	return binary.Write(out, s.byteOrder, s.fromVolume(v))
}
