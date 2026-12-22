package mixing

type StereoIntOutput struct {
	BitsPerSample int
}

func (out StereoIntOutput) MixTo(dst [][]int32, src []StereoFrame) [][]int32 {
	src = src[:intFrameCount(dst, len(src))]
	if len(dst) == 2 {
		for index, pair := range src {
			dst[0][index] = pair[0].ToIntSample(out.BitsPerSample)
			dst[1][index] = pair[1].ToIntSample(out.BitsPerSample)
		}
		return dst
	}

	for index, pair := range src {
		writeIntFrame(dst, index, out.BitsPerSample, pair.ToChannels(len(dst)))
	}

	return dst
}
