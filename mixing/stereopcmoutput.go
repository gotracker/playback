package mixing

import (
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
)

type StereoPCMOutput struct {
	Channels  int
	Formatter sampling.Formatter
}

func (out StereoPCMOutput) MixTo(dst []byte, src []StereoFrame) []byte {
	return appendPCM(dst, len(src), out.Channels, out.Formatter, func(index int) volume.Matrix {
		return src[index].ToChannels(out.Channels)
	})
}
