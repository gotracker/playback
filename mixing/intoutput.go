package mixing

import "github.com/gotracker/playback/mixing/volume"

type IntOutput struct {
	BitsPerSample int
	Gain          volume.Volume
}

func intFrameCount(dst [][]int32, frames int) int {
	switch len(dst) {
	case 1, 2, 4:
		for _, lane := range dst {
			frames = min(frames, len(lane))
		}

		return frames
	default:
		return 0
	}
}

func writeIntFrame(dst [][]int32, index, bits int, frame volume.Matrix) {
	for lane, samples := range dst {
		samples[index] = frame.Get(lane).ToIntSample(bits)
	}
}

func (out IntOutput) MixTo(dst [][]int32, src MixBuffer) [][]int32 {
	for index, frame := range src[:intFrameCount(dst, len(src))] {
		writeIntFrame(dst, index, out.BitsPerSample, frame.Apply(out.Gain).ToChannels(len(dst)))
	}

	return dst
}
