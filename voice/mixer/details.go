package mixer

import (
	"time"

	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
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

func (d Details) PrepareVoiceData(pan panning.Position) *mixing.Data {
	data := d.PrepareData()
	data.Volume = 1
	if d.Buffer != nil {
		data.PanMatrix = d.Buffer.Pan.Set(d.Panmixer, pan, d.StereoSeparation)
	} else {
		data.PanMatrix = d.Panmixer.GetMixingMatrix(pan, d.StereoSeparation)
	}

	return data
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
