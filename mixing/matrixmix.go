package mixing

import "github.com/gotracker/playback/mixing/volume"

type MatrixMix volume.Matrix

func (gain MatrixMix) Mix(dst, src MixBuffer) {
	for index, sample := range src[:min(len(dst), len(src))] {
		if sample.Channels == 0 {
			continue
		}

		dst[index].Accumulate(volume.Matrix(gain).ApplyToMatrix(sample))
	}
}
