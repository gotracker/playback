package pcm

import (
	"encoding/binary"
	"math"

	"github.com/gotracker/playback/mixing/volume"
)

type sampleEncoder func([]byte, volume.Volume)

func truncatePCM(value, scale, bias volume.Volume) uint16 {
	if value != value {
		return uint16(bias)
	}
	units := min(max(value*scale+bias, bias-scale), bias+scale-1)
	return uint16(int32(units))
}

var sampleEncoders = [...]sampleEncoder{
	SampleDataFormat8BitUnsigned: func(dst []byte, value volume.Volume) {
		dst[0] = byte(truncatePCM(value, 128, 128))
	},
	SampleDataFormat8BitSigned: func(dst []byte, value volume.Volume) {
		dst[0] = byte(truncatePCM(value, 128, 0))
	},
	SampleDataFormat16BitLEUnsigned: func(dst []byte, value volume.Volume) {
		binary.LittleEndian.PutUint16(dst, truncatePCM(value, 32768, 32768))
	},
	SampleDataFormat16BitLESigned: func(dst []byte, value volume.Volume) {
		binary.LittleEndian.PutUint16(dst, truncatePCM(value, 32768, 0))
	},
	SampleDataFormat16BitBEUnsigned: func(dst []byte, value volume.Volume) {
		binary.BigEndian.PutUint16(dst, truncatePCM(value, 32768, 32768))
	},
	SampleDataFormat16BitBESigned: func(dst []byte, value volume.Volume) {
		binary.BigEndian.PutUint16(dst, truncatePCM(value, 32768, 0))
	},
	SampleDataFormat32BitLEFloat: func(dst []byte, value volume.Volume) {
		binary.LittleEndian.PutUint32(dst, math.Float32bits(float32(value)))
	},
	SampleDataFormat32BitBEFloat: func(dst []byte, value volume.Volume) {
		binary.BigEndian.PutUint32(dst, math.Float32bits(float32(value)))
	},
	SampleDataFormat64BitLEFloat: func(dst []byte, value volume.Volume) {
		binary.LittleEndian.PutUint64(dst, math.Float64bits(float64(value)))
	},
	SampleDataFormat64BitBEFloat: func(dst []byte, value volume.Volume) {
		binary.BigEndian.PutUint64(dst, math.Float64bits(float64(value)))
	},
}
