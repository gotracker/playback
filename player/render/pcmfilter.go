package render

import "github.com/gotracker/playback/mixing"

type PCMFilter interface {
	SetPlaybackRate(int)
	Stereo([]mixing.StereoFrame)
	ProcessBuffer(mixing.MixBuffer, int)
}
