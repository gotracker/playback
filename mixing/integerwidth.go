package mixing

import (
	"math"

	"github.com/gotracker/playback/mixing/volume"
)

type integerWidth int64

func (width integerWidth) apply(leftSample, rightSample volume.Volume) (volume.Volume, volume.Volume) {
	return width.applyUnits(int64(leftSample*MixScale), int64(rightSample*MixScale))
}

func (width integerWidth) applyUnits(left, right int64) (volume.Volume, volume.Volume) {
	if width != 128 {
		mid := (left + right) / 2
		side := (left - right) * int64(width) / 256
		left, right = mid+side, mid-side
	}

	return VolumeFromMixUnits(left), VolumeFromMixUnits(right)
}

func VolumeFromMixUnits(units int64) volume.Volume {
	const step = MixScale / 32768
	value := float32(units)
	if rounded := int64(value); rounded > units && rounded&(step-1) == step/2 {
		value = math.Nextafter32(value, value-MixScale)
	}

	return volume.Volume(value) / MixScale
}

func applyIntegerWidth(bus *StereoMixer, separation float32) {
	width := newStereoWidth(separation).integerWidth()
	for index, pair := range bus.Frames {
		left, right := int64(pair[0]*MixScale), int64(pair[1]*MixScale)
		if index < len(bus.summed) {
			sum := bus.summed[index]
			if pair[0] == volume.Volume(sum[0])/MixScale {
				left = int64(sum[0])
			}

			if pair[1] == volume.Volume(sum[1])/MixScale {
				right = int64(sum[1])
			}
		}

		bus.Frames[index][0], bus.Frames[index][1] = width.applyUnits(left, right)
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
