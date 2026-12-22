package mixing

import (
	"math"

	"github.com/gotracker/playback/mixing/volume"
)

type integerWidth int64

func (width integerWidth) apply(leftSample, rightSample volume.Volume) (volume.Volume, volume.Volume) {
	left, right := int64(leftSample*MixScale), int64(rightSample*MixScale)
	if width != 128 {
		mid := (left + right) / 2
		side := (left - right) * int64(width) / 256
		left, right = mid+side, mid-side
	}

	return mixerVolume(left), mixerVolume(right)
}

func mixerVolume(units int64) volume.Volume {
	const step = MixScale / 32768
	value := float32(units)
	if rounded := int64(value); rounded > units && rounded&(step-1) == step/2 {
		value = math.Nextafter32(value, value-MixScale)
	}

	return volume.Volume(value) / MixScale
}

func applyIntegerWidth(frames []StereoFrame, separation float32) {
	width := newStereoWidth(separation).integerWidth()
	for index, pair := range frames {
		frames[index][0], frames[index][1] = width.apply(pair[0], pair[1])
	}
}

func applyIntegerPremixWidth(frames MixBuffer, separation float32) {
	width := newStereoWidth(separation).integerWidth()
	for index := range frames {
		sample := &frames[index]
		if sample.Channels != 2 && sample.Channels != 4 {
			continue
		}

		pair := &sample.StaticMatrix
		pair[0], pair[1] = width.apply(pair[0], pair[1])
		if sample.Channels == 4 {
			pair[2], pair[3] = width.apply(pair[2], pair[3])
		}
	}
}
