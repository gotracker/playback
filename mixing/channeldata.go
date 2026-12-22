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

type stemResidual struct {
	frame int
	lane  int
	units int32
}

func (data *Data) Reset(samples int) {
	data.Data.Reset(samples)
	*data = Data{Data: data.Data, SamplesLen: samples, residuals: data.residuals[:0]}
}

func (channels ChannelData) UseIntegerStems() {
	for index := range channels {
		channels[index].integerStem = true
	}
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

// ChannelData is a single channel's data
type ChannelData []Data
