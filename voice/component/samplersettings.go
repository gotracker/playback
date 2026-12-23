package component

import (
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/voice/loop"
	"github.com/gotracker/playback/voice/pcm"
	"github.com/gotracker/playback/voice/types"
)

type SamplerSettings[TPeriod types.Period, TMixingVolume, TVolume types.Volume] struct {
	Sample              pcm.Sample
	DownmixToMono       bool
	DefaultVolume       TVolume
	MixVolume           TMixingVolume
	WholeLoop           loop.Loop
	SustainLoop         loop.Loop
	CubicInterpolation  bool
	IntegerLinear       bool
	Resampler           *sampling.Resampler
	InstrumentResampler *sampling.Resampler
	Paula               *sampling.PaulaSettings
}
