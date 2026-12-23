package sampling

import "github.com/gotracker/playback/mixing/volume"

type SincWindow struct {
	taps [8]int32
}

func (window *SincWindow) Set(index int, value volume.Volume) {
	window.taps[index] = int32(max(-32768, min(32767, value*32768)))
}

func (window *SincWindow) Push(value volume.Volume) {
	copy(window.taps[:], window.taps[1:])
	window.Set(7, value)
}

func (window *SincWindow) Filter(resampler *Resampler, phase uint32, step Increment) volume.Volume {
	return window.filter(resampler.row(phase, step), resampler.fixed != nil)
}

func (window *SincWindow) filter(row *coefficients, fixed bool) volume.Volume {
	taps := &window.taps
	first := taps[0]*int32(row[0]) + taps[1]*int32(row[1]) + taps[2]*int32(row[2]) + taps[3]*int32(row[3])
	last := taps[4]*int32(row[4]) + taps[5]*int32(row[5]) + taps[6]*int32(row[6]) + taps[7]*int32(row[7])
	if fixed {
		return volume.Volume((first/2+last/2)/16384) / 32768
	}

	return volume.Volume((first+last)/32768) / 32768
}
