package mixing

import (
	"math"

	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
)

type CardDAC struct {
	clock, divisor int
	levels         volume.Volume
	mono           bool
	scale, phase   int64
	previous       StereoFrame
	history        [8]volume.Matrix
	output         *sampling.Resampler
	position       sampling.Pos
}

func NewCardDAC(clock, divisor, bits int, mono bool) *CardDAC {
	if clock <= 0 || divisor <= 0 {
		return nil
	}

	dac := &CardDAC{clock: clock, divisor: divisor, mono: mono, output: sampling.NewResampler(sampling.SINC8LP)}
	if bits > 0 {
		dac.levels = volume.Volume(uint32(1) << (min(24, bits) - 1))
	}

	return dac
}

func (dac *CardDAC) quantize(pair StereoFrame) StereoFrame {
	if dac.levels == 0 {
		return StereoFrame{}
	}

	if dac.mono {
		mono := (pair[0] + pair[1]) * 0.5
		pair = StereoFrame{mono, mono}
	}

	for side, sample := range pair {
		units := volume.Volume(math.Round(float64(sample * dac.levels)))
		pair[side] = min(dac.levels-1, max(-dac.levels, units)) / dac.levels
	}

	return pair
}

func (dac *CardDAC) SetPlaybackRate(rate int) {
	scale := int64(rate) * int64(dac.divisor)
	if scale <= 0 || scale == dac.scale {
		return
	}

	if dac.scale != 0 {
		dac.phase = dac.phase * scale / dac.scale
	}

	dac.scale = scale
	dac.position = dac.position.WithIncrement(sampling.Increment((int64(dac.clock) << 32) / scale))
}

func (dac *CardDAC) Process(pair StereoFrame) StereoFrame {
	if dac.levels == 0 || dac.scale == 0 {
		return StereoFrame{}
	}

	clock := int64(dac.clock)
	if dac.scale == clock {
		dac.previous = pair
		return dac.quantize(pair)
	}

	dac.phase += clock
	for dac.phase >= dac.scale {
		dac.phase -= dac.scale
		fraction := volume.Volume(dac.phase) / volume.Volume(clock)
		value := dac.quantize(StereoFrame{
			pair[0] + (dac.previous[0]-pair[0])*fraction,
			pair[1] + (dac.previous[1]-pair[1])*fraction,
		})
		copy(dac.history[:], dac.history[1:])
		dac.history[7] = volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{value[0], value[1]}}
	}

	dac.previous = pair
	dac.position.SetPhase(uint32((dac.phase << 32) / dac.scale))
	result := dac.output.Filter(dac.position, &dac.history)
	return StereoFrame{result.Get(0), result.Get(1)}
}

func (dac *CardDAC) Stereo(frames []StereoFrame) {
	for index, pair := range frames {
		frames[index] = dac.Process(pair)
	}
}
