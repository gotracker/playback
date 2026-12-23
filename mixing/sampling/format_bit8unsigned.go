package sampling

import (
	"encoding/binary"
	"io"

	"github.com/gotracker/playback/mixing/volume"
)

// Sample8BitUnsigned is an unsigned 8-bit sample
type Sample8BitUnsigned struct{}

// toVolume returns the volume value for the sample
func (Sample8BitUnsigned) toVolume(v uint8) volume.Volume {
	return volume.Volume(int8(v-uint8(cSample8BitDataCoeff))) * cSample8BitVolumeCoeff
}

// fromVolume returns the volume value for the sample
func (Sample8BitUnsigned) fromVolume(v volume.Volume) uint8 {
	return uint8(v.ToUintSample(8))
}

// Size returns the size of the sample in bytes
func (Sample8BitUnsigned) Size() int {
	return cSample8BitBytes
}

// ReadAt reads a value from the slice provided in the byte order provided
func (s Sample8BitUnsigned) ReadAt(data []byte, ofs int64) (volume.Volume, error) {
	sample := sampleAt(data, ofs, s.Size())
	if sample == nil {
		return 0, io.EOF
	}

	return s.toVolume(sample[0]), nil
}

// WriteAt writes a value to the slice provided in the byte order provided
func (s Sample8BitUnsigned) WriteAt(data []byte, ofs int64, v volume.Volume) error {
	sample := sampleAt(data, ofs, s.Size())
	if sample == nil {
		return io.EOF
	}

	sample[0] = s.fromVolume(v)
	return nil
}

// Write writes a value to the Writer provided in the byte order provided
func (s Sample8BitUnsigned) Write(out io.Writer, v volume.Volume) error {
	return binary.Write(out, binary.LittleEndian, s.fromVolume(v))
}
