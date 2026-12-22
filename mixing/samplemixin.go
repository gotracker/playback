package mixing

import (
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
)

// SampleMixIn is the parameters for mixing in a sample into a MixBuffer
type SampleMixIn struct {
	Sample    sampling.Sampler
	StaticVol volume.Volume
	PanMatrix panning.PanMixer
	MixPos    int
	MixLen    int
}
