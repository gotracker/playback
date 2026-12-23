package mixing

import (
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/volume"
)

// Data is a single buffer of data at a specific panning position
type Data struct {
	Data        MixBuffer
	PanMatrix   panning.PanMixer
	Volume      volume.Volume
	Pos         int
	SamplesLen  int
	Flush       func()
	outputWidth outputWidth[MixBuffer]
	integerStem bool
	residuals   []stemResidual
}

func (data *Data) Reset(samples int) {
	data.Data.Reset(samples)
	*data = Data{Data: data.Data, SamplesLen: samples, residuals: data.residuals[:0]}
}

func (data *Data) SetOutputSeparation(separation float32) {
	data.outputWidth = outputWidth[MixBuffer]{separation: separation}
	if separation != 1 {
		data.outputWidth.apply = applyPremixWidth
	}
}

func (data *Data) SetIntegerOutputSeparation(separation float32) {
	data.outputWidth = outputWidth[MixBuffer]{
		separation: separation,
		apply:      applyIntegerPremixWidth,
	}
}

func (data *Data) SetIntegerOutputRamp(gain volume.Volume, prefix []volume.Volume) {
	data.outputWidth.gain = gain
	data.outputWidth.prefix = prefix
}
