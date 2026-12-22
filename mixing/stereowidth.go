package mixing

import "github.com/gotracker/playback/mixing/volume"

type stereoWidth struct {
	side volume.Volume
}

func newStereoWidth(separation float32) stereoWidth {
	return stereoWidth{
		side: volume.Volume(max(0, separation) * 0.5),
	}
}

func (width stereoWidth) integerWidth() integerWidth {
	return integerWidth(width.side*256 + 0.5)
}

func (width stereoWidth) apply(left, right volume.Volume) (volume.Volume, volume.Volume) {
	if width.side == 0.5 {
		return left, right
	}

	mid := (left + right) * 0.5
	side := (right - left) * width.side
	return mid - side, mid + side
}

func (width stereoWidth) applyMatrix(in volume.Matrix) volume.Matrix {
	if in.Channels == 4 {
		in.StaticMatrix[0], in.StaticMatrix[1] = width.apply(in.StaticMatrix[0], in.StaticMatrix[1])
		in.StaticMatrix[2], in.StaticMatrix[3] = width.apply(in.StaticMatrix[2], in.StaticMatrix[3])
		return in
	}

	dry := in.AsStereo()
	dry.StaticMatrix[0], dry.StaticMatrix[1] = width.apply(dry.StaticMatrix[0], dry.StaticMatrix[1])
	return dry
}

func applyStereoWidth(frames []StereoFrame, separation float32) {
	width := newStereoWidth(separation)
	for index, pair := range frames {
		frames[index][0], frames[index][1] = width.apply(pair[0], pair[1])
	}
}

func applyPremixWidth(frames MixBuffer, separation float32) {
	width := newStereoWidth(separation)
	for index, sample := range frames {
		if sample.Channels == 2 || sample.Channels == 4 {
			frames[index] = width.applyMatrix(sample)
		}
	}
}
