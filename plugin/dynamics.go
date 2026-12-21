package plugin

import (
	"math"
	"math/bits"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
)

func logGain(sample float32, edge, shift int) float32 {
	value := uint32(1 << 31)
	if sample > -1<<31 && sample < 1<<31 {
		value = uint32(int32(sample))
	}

	negative := value >= 1<<31
	if negative {
		value = -value
	}

	leading := min(edge, bits.LeadingZeros32(value))
	value <<= leading
	exponent := edge - leading + int(value>>31)
	value = uint32(exponent)<<(31-shift) | (value&0x7fffffff)>>shift
	if negative {
		value = ^value | 1<<31
	}

	return float32(int32(value))
}

type compressor struct {
	parameters
	rate, cursor int
	buffer       []mixing.StereoFrame
	peak         float32
}

func (comp *compressor) Process(input, output []mixing.StereoFrame, context Context) {
	if context.Rate != comp.rate {
		comp.buffer = make([]mixing.StereoFrame, max(1, context.Rate/5))
		comp.rate, comp.cursor, comp.peak, comp.pending = context.Rate, 0, 0, 0
	}

	params := comp.values
	perMS := float32(comp.rate) / 1000
	gain := float32(math.Pow(10, float64((params[0]*120-60)/20)))
	attack := float32(math.Pow(10, float64(-1/((0.01+499.99*params[1])*perMS))))
	release := float32(math.Pow(10, float64(-1/((50+2950*params[2])*perMS))))
	threshold := min(float32((math.Log2(math.Pow(10, float64((params[3]*60-60)/20)))+32)/32), 1)
	ratio := 1 - 1/(1+params[4]*99)

	// OpenMPT's DMO Compressor divides the entire read offset by 4096.
	// Using the nominal pre-delay directly would change the onset of saved songs.
	delay := (int(params[5]*4*perMS+2) + len(comp.buffer) - 1) / 4096
	for frame, pair := range input {
		comp.buffer[comp.cursor] = pair
		mono := float32(math.Abs(float64(pair[0]))+math.Abs(float64(pair[1]))) * (1 << 29)
		level := float32(math.Abs(float64(logGain(mono, 31, 5)))) / (1 << 31)
		coefficient := attack
		if comp.peak > level {
			coefficient = release
		}

		comp.peak = level + (comp.peak-level)*coefficient
		compressed := (threshold-max(threshold, comp.peak))*ratio + 0.9999999
		encoded := uint32(compressed * (1 << 31))
		mantissa, exponent := encoded<<5, encoded>>26
		if exponent != 0 {
			mantissa |= 1 << 31
			exponent--
		}

		scale := volume.Volume(float32(mantissa>>(31-exponent)) / (1 << 31) * gain)
		dry := comp.buffer[(comp.cursor+delay)%len(comp.buffer)]
		output[frame] = mixing.StereoFrame{dry[0] * scale, dry[1] * scale}
		comp.cursor = (comp.cursor + len(comp.buffer) - 1) % len(comp.buffer)
		comp.pending = max(comp.pending-1, 0)
		if pair != (mixing.StereoFrame{}) {
			comp.pending = delay
		}
	}
}

type gargle struct {
	parameters
	rate, phase int
}

func (effect *gargle) Process(input, output []mixing.StereoFrame, context Context) {
	if effect.rate != context.Rate {
		effect.phase, effect.rate = 0, context.Rate
	}

	frequency := 1 + int(math.Round(float64(effect.values[0]*999)))
	period := max(2, context.Rate/frequency)
	half := period / 2
	if effect.phase >= period {
		effect.phase = 0
	}

	for frame, pair := range input {
		if effect.values[1] < 0.5 {
			position := volume.Volume(effect.phase)
			if effect.phase >= half {
				position = volume.Volume(period - effect.phase)
			}

			factor := 1 / volume.Volume(half)
			output[frame] = mixing.StereoFrame{pair[0] * position * factor, pair[1] * position * factor}
		} else if effect.phase < half {
			output[frame] = pair
		} else {
			output[frame] = mixing.StereoFrame{}
		}

		effect.phase = (effect.phase + 1) % period
	}
}
