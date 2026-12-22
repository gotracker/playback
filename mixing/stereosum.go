package mixing

import "github.com/gotracker/playback/mixing/volume"

type stereoSum[Sample ~int32 | ~float32, Frame ~[2]Sample] struct{}

func (stereoSum[Sample, Frame]) Mix(dst, src []Frame) {
	for index, pair := range src {
		dst[index][0] += pair[0]
		dst[index][1] += pair[1]
	}
}

type StereoSum = stereoSum[volume.Volume, StereoFrame]
type integerSum = stereoSum[int32, mixFrame]
