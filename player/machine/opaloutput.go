package machine

import (
	"github.com/gotracker/opl2"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
)

const (
	opalRate   = 49716
	opalGain   = 6169
	opalPreamp = 48
)

type opalOutput struct {
	chip              *opl2.Opal
	factor            int64
	rate, phase       int64
	previous, current [2]int16
}

func newOpalOutput(rate int) *opalOutput {
	return &opalOutput{chip: opl2.NewOpal(opalRate), rate: int64(rate), factor: opalGain}
}

func (stream *opalOutput) setPreamp(level int) {
	stream.factor = (int64(level) << 16) / opalPreamp * opalGain >> 16
}

func (stream *opalOutput) render(buffer mixing.MixBuffer) {
	for frame := range buffer {
		for stream.phase >= stream.rate {
			stream.previous = stream.current
			stream.current[0], stream.current[1] = stream.chip.Output()
			stream.phase -= stream.rate
		}

		fraction := (stream.phase*65536 + stream.rate/2) / stream.rate
		buffer[frame] = volume.Matrix{Channels: 2}
		for side, previous := range stream.previous {
			delta := int64(stream.current[side]) - int64(previous)
			sample := int64(previous) + delta*fraction/65536
			buffer[frame].StaticMatrix[side] = mixing.VolumeFromMixUnits(sample * stream.factor)
		}

		stream.phase += opalRate
	}
}
