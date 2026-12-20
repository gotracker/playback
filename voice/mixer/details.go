package mixer

import (
	"time"

	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing"
)

type Details struct {
	Mix              *mixing.Mixer
	Telemetry        *mixing.Telemetry
	Buffer           *Buffer
	Panmixer         mixing.PanMixer
	SampleRate       frequency.Frequency
	StereoSeparation float32
	Samples          int
	Duration         time.Duration
}

type Buffer struct {
	Data     mixing.Data
	Pan      mixing.PanBuffer
	Hardware []int32
}

func (d Details) PrepareData() *mixing.Data {
	if d.Buffer == nil {
		return &mixing.Data{Data: d.Mix.NewMixBuffer(d.Samples), SamplesLen: d.Samples}
	}

	data := &d.Buffer.Data
	if d.Telemetry != nil && cap(data.Data) < d.Samples {
		d.Telemetry.BufferGrowth++
	}

	data.Data.Reset(d.Samples)
	*data = mixing.Data{Data: data.Data, SamplesLen: d.Samples}
	return data
}
