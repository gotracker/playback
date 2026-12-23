package sampling

import (
	"math"
	"sync"

	"github.com/gotracker/playback/mixing/volume"
)

type Mode uint8

const (
	Nearest Mode = iota
	Linear
	Cubic
	SINC8LP
	SINC8
)

type Window uint8

const (
	Hann Window = iota
	Hamming
	BlackmanExact
	Blackman3T61
	Blackman3T67
	Blackman4T92
	Blackman4T74
	Kaiser4T
)

type coefficients [8]int16
type firTable [8193]coefficients
type polyTable [4096]coefficients

type Resampler struct {
	mode     Mode
	override bool
	fixed    *firTable
	adaptive *[3]polyTable
}

func (resampler *Resampler) Mode() Mode {
	if resampler == nil {
		return Linear
	}

	return resampler.mode
}

func OpenMPTResampler() *Resampler { return NewResampler(SINC8LP) }

func NewResamplerOverride(mode Mode) *Resampler {
	resampler := NewResampler(mode)
	resampler.override = true
	return resampler
}

func (resampler *Resampler) OverridesMetadata() bool {
	return resampler != nil && resampler.override
}

func NewResampler(mode Mode) *Resampler {
	switch mode {
	case Nearest, Linear, Cubic:
		return &Resampler{mode: mode}
	case SINC8:
		return &Resampler{mode: mode, fixed: defaultFIR()}
	default:
		return &Resampler{mode: SINC8LP, adaptive: polyphase()}
	}
}

var defaultFIR = sync.OnceValue(func() *firTable { return NewSINC8(0.97, Kaiser4T).fixed })

func NewSINC8(cutoff float64, window Window) *Resampler {
	weights := [...][4]float64{
		{0.5, -0.5},
		{0.54, -0.46},
		{0.42, -0.5, 0.08},
		{0.44959, -0.49364, 0.05677},
		{0.42323, -0.49755, 0.07922},
		{0.35875, -0.48829, 0.14128, -0.01168},
		{0.40217, -0.49703, 0.09392, -0.00183},
		{0.40243, -0.49804, 0.09831, -0.00122},
	}

	if window > Kaiser4T {
		window = Kaiser4T
	}

	if !(cutoff > 0 && cutoff <= 1) {
		cutoff = 0.97
	}

	windowed := weights[window]
	table := new(firTable)
	for phase := range table {
		var taps [8]float64
		var sum float64
		for index := range taps {
			position := float64(index-3) - float64(phase)/8192
			value := cutoff
			if position != 0 {
				angle := (2 * math.Pi / 7) * (position + 3.5)
				weight := windowed[0] + windowed[1]*math.Cos(angle) + windowed[2]*math.Cos(2*angle) + windowed[3]*math.Cos(3*angle)
				value = weight * (math.Sin(cutoff*(position*math.Pi)) / (position * math.Pi))
			}

			taps[index] = value
			sum += value
		}

		for index, value := range taps {
			quantized := math.Floor(0.5 + 32768*value*(1/sum))
			table[phase][index] = int16(max(-32768, min(32767, quantized)))
		}
	}

	return &Resampler{mode: SINC8, fixed: table}
}

func besselZero(value float64) float64 {
	sum, term := 1.0, 1.0
	for divisor := 2.0; term > 1e-7*sum; divisor += 2 {
		term = term * (value * value) / (divisor * divisor)
		sum += term
	}

	return sum
}

var polyphase = sync.OnceValue(func() *[3]polyTable {
	tables := new([3]polyTable)
	for table, config := range [3][2]float64{{9.6377, 0.97}, {8.5, 0.5}, {7, 0.425}} {
		beta, cutoff := config[0], config[1]
		norm := besselZero(beta)
		for phase := range tables[table] {
			for index := range 8 {
				position := float64(3-index) + float64(phase)/4096
				value := 1.0
				if position != 0 {
					angle := position * (math.Pi * cutoff)
					value = math.Sin(angle) * besselZero(beta*math.Sqrt(1-position*position/16)) / (norm * angle)
				}

				tables[table][phase][index] = int16(max(-32768, min(32767, math.Round(value*cutoff*32768))))
			}
		}
	}

	return tables
})

func (resampler *Resampler) row(phase uint32, step Increment) *coefficients {
	if resampler.fixed != nil {
		return &resampler.fixed[((phase>>16)+4)>>3]
	}

	band := 0
	if step > 0x180000000 || step < -0x180000000 {
		band = 2
	} else if step > 0x130000000 || step < -0x130000000 {
		band = 1
	}

	return &resampler.adaptive[band][phase>>20]
}

func (resampler *Resampler) Filter(pos Pos, samples *[8]volume.Matrix) volume.Matrix {
	row := resampler.row(pos.Phase(), pos.increment)
	result := volume.Matrix{Channels: samples[3].Channels}
	for channel := range result.Channels {
		var sums [2]int32
		for index, weight := range row {
			sample := int32(max(-32768, min(32767, samples[index].Get(channel)*32768)))
			sums[index/4] += sample * int32(weight)
		}

		value := (sums[0] + sums[1]) / 32768
		if resampler.fixed != nil {
			value = (sums[0]/2 + sums[1]/2) / 16384
		}

		result.Set(channel, volume.Volume(value)/32768)
	}

	return result
}
