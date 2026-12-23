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

func (v *InterleavedView) LinearStereo(frame int, fraction volume.Volume) (volume.Volume, volume.Volume) {
	base := frame * 2
	var left, right, nextLeft, nextRight volume.Volume
	switch {
	case v.native != nil:
		pair := v.native[base : base+4]
		left, right, nextLeft, nextRight = pair[0], pair[1], pair[2], pair[3]
	case !v.wide:
		pair := v.raw[base : base+4]
		mask := byte(v.mask)
		left = volume.Volume(int8(pair[0]^mask)) * cSample8BitVolumeCoeff
		right = volume.Volume(int8(pair[1]^mask)) * cSample8BitVolumeCoeff
		nextLeft = volume.Volume(int8(pair[2]^mask)) * cSample8BitVolumeCoeff
		nextRight = volume.Volume(int8(pair[3]^mask)) * cSample8BitVolumeCoeff
	default:
		pair := v.raw[base*2 : base*2+8]
		left = volume.Volume(int16(binary.LittleEndian.Uint16(pair)^v.mask)) * cSample16BitVolumeCoeff
		right = volume.Volume(int16(binary.LittleEndian.Uint16(pair[2:])^v.mask)) * cSample16BitVolumeCoeff
		nextLeft = volume.Volume(int16(binary.LittleEndian.Uint16(pair[4:])^v.mask)) * cSample16BitVolumeCoeff
		nextRight = volume.Volume(int16(binary.LittleEndian.Uint16(pair[6:])^v.mask)) * cSample16BitVolumeCoeff
	}

	if fraction > 0 {
		left += fraction * (nextLeft - left)
		right += fraction * (nextRight - right)
	}

	return left, right
}
