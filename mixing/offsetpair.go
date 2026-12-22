package mixing

import "github.com/gotracker/playback/mixing/volume"

type offsetPair [2]int64

func decayOffset(units int64) int64 {
	if units > 0 {
		return units - (units+255)/256
	}

	return units - (units-255)/256
}

func (pair *offsetPair) mix(start, end int, dst []StereoFrame, stem MixBuffer, integer []mixFrame) {
	for index := start; index < end && *pair != (offsetPair{}); index++ {
		for lane, units := range pair {
			units = decayOffset(units)
			pair[lane] = units
			if len(integer) != 0 {
				integer[index][lane] += int32(units)
			} else if dst != nil {
				dst[index][lane] += volume.Volume(units) / MixScale
			} else {
				stem[index].StaticMatrix[lane] += volume.Volume(units) / MixScale
			}
		}
	}
}
