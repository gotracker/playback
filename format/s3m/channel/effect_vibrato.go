package channel

import (
	"fmt"

	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

// Vibrato defines a vibrato effect
type Vibrato ChannelCommand // 'H'

func (e Vibrato) String() string {
	return fmt.Sprintf("H%0.2x", DataEffect(e))
}

func (e Vibrato) Tick(ch index.Channel, m machine.Machine[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning], tick int) error {
	return vibratoTick(ch, m, tick, DataEffect(e), false)
}

func vibratoTick(ch index.Channel, m machine.Machine[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning], tick int, param DataEffect, fine bool) error {
	mem, err := machine.GetChannelMemory[*Memory](m, ch)
	if err != nil {
		return err
	}

	rate, depth := mem.vibratoParams(param, fine)
	if speed, apply := mem.oscillatorTick(tick, rate); apply {
		return withOscillatorDo(ch, m, speed, 127, machine.OscillatorVibrato, func(value float32) error {
			delta := -int(value) * depth / 64
			if mem.FT2Waveforms() && !mem.quarterPeriods {
				delta /= 2
			}

			return m.SetChannelPeriodDelta(ch, period.Delta(delta))
		})
	}

	return nil
}

func (e Vibrato) TraceData() string {
	return e.String()
}
