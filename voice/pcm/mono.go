package pcm

import (
	"encoding/binary"

	"github.com/gotracker/playback/mixing/volume"
)

type MonoView struct {
	raw    []byte
	native []volume.Volume
	mask   uint16
	wide   bool
}

func ViewMono(sample Sample) (MonoView, bool) {
	var view MonoView
	var data *SampleData
	switch reader := sample.(type) {
	case *PCMReader[Sample8BitSigned]:
		data = &reader.SampleData
	case *PCMReader[Sample8BitUnsigned]:
		data, view.mask = &reader.SampleData, 0x80
	case *PCMReader[Sample16BitSigned]:
		data, view.wide = &reader.SampleData, true
	case *PCMReader[Sample16BitUnsigned]:
		data, view.wide, view.mask = &reader.SampleData, true, 0x8000
	case *SampleReaderNative:
		if reader.channels == 1 && reader.length > 0 && len(reader.packed) == reader.length {
			return MonoView{native: reader.packed}, true
		}
		return MonoView{}, false
	default:
		return MonoView{}, false
	}

	if data.channels != 1 || data.length <= 0 {
		return MonoView{}, false
	}

	size := data.length
	if view.wide {
		if data.byteOrder != binary.LittleEndian || size > len(data.data)/2 {
			return MonoView{}, false
		}

		size *= 2
	}

	if size > len(data.data) {
		return MonoView{}, false
	}

	view.raw = data.data[:size:size]
	return view, true
}

func (v *MonoView) At(idx int) volume.Volume {
	if v.native != nil {
		return v.native[idx]
	}

	if !v.wide {
		return volume.Volume(int8(v.raw[idx]^byte(v.mask))) * cSample8BitVolumeCoeff
	}

	bits := binary.LittleEndian.Uint16(v.raw[idx*2:])
	return volume.Volume(int16(bits^v.mask)) * cSample16BitVolumeCoeff
}
