package pcm

import (
	"encoding/binary"

	"github.com/gotracker/playback/mixing/volume"
)

type MonoView = InterleavedView

type InterleavedView struct {
	raw    []byte
	native []volume.Volume
	mask   uint16
	wide   bool
}

func ViewMono(sample Sample) (MonoView, bool) {
	return ViewInterleaved(sample, 1)
}

func ViewInterleaved(sample Sample, channels int) (InterleavedView, bool) {
	if channels != 1 && channels != 2 && channels != 4 {
		return InterleavedView{}, false
	}

	var view InterleavedView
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
		if reader.channels == channels && reader.length > 0 && len(reader.packed)/channels == reader.length {
			return InterleavedView{native: reader.packed}, true
		}

		return InterleavedView{}, false
	default:
		return InterleavedView{}, false
	}

	if data.channels != channels || data.length <= 0 || data.length > len(data.data)/channels {
		return InterleavedView{}, false
	}

	size := data.length * channels
	if view.wide {
		if data.byteOrder != binary.LittleEndian || size > len(data.data)/2 {
			return InterleavedView{}, false
		}

		size *= 2
	}

	view.raw = data.data[:size:size]
	return view, true
}

func (v *InterleavedView) At(idx int) volume.Volume {
	if v.native != nil {
		return v.native[idx]
	}

	if !v.wide {
		return volume.Volume(int8(v.raw[idx]^byte(v.mask))) * cSample8BitVolumeCoeff
	}

	bits := binary.LittleEndian.Uint16(v.raw[idx*2:])
	return volume.Volume(int16(bits^v.mask)) * cSample16BitVolumeCoeff
}
