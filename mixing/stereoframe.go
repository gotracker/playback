package mixing

import "github.com/gotracker/playback/mixing/volume"

// StereoFrame is one interleaved pair of floating-point samples.
type StereoFrame [2]volume.Volume

func (frame *StereoFrame) addGain(left, right volume.Volume, gain StereoFrame) {
	frame[0] += left.ApplySingle(gain[0])
	frame[1] += right.ApplySingle(gain[1])
}
