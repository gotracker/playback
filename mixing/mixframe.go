package mixing

import "github.com/gotracker/playback/mixing/volume"

const MixScale = 1 << 27

type mixFrame [2]int64

func integerProduct(input, level volume.Volume) int64 {
	return int64(float64(input) * float64(level) * MixScale)
}

func (frame *mixFrame) addGain(left, right volume.Volume, gain StereoFrame) {
	frame[0] += integerProduct(left, gain[0])
	frame[1] += integerProduct(right, gain[1])
}
