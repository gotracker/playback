package plugin

import (
	"math"
	"math/bits"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
)

type distortion struct {
	parameters
	rate  int
	state [2][3]float32
}

func (effect *distortion) PositionChanged() {
	effect.state = [2][3]float32{}
	effect.pending = 0
}

func (effect *distortion) Process(input, output []mixing.StereoFrame, context Context) {
	if context.Rate != effect.rate {
		effect.PositionChanged()
		effect.rate = context.Rate
	}

	params := effect.values
	radians := func(value float32) float64 {
		return float64(2 * float32(math.Pi) * min((100+value*7900)/float32(effect.rate), 0.5))
	}

	preFeedback := float32(math.Sqrt((2*math.Cos(radians(params[2])) + 3) / 5))
	preGain := float32(math.Sqrt(float64(1 - preFeedback*preFeedback)))
	edge := int(2 + params[1]*29)
	shift := bits.Len(uint(edge))
	normalize := [...]float32{1, 1, 1.5, 1, 1.75, 1.4, 1.17, 1, 1.88, 1.76, 1.5, 1.36, 1.25, 1.15, 1.07, 1, 1.94, 1.82, 1.72, 1.63, 1.55, 1.48, 1.41, 1.35, 1.29, 1.24, 1.19, 1.15, 1.11, 1.07, 1.03, 1}
	band := float32(math.Tan(0.5 * radians(params[4])))
	center := -float32(math.Cos(radians(params[3])))
	width := (1 - band) / (1 + band)
	gain := float32(math.Pow(10, float64((params[0]*60-60)/20))) * float32(math.Sqrt(float64(1-center*center))) * float32(math.Sqrt(float64(max(0, 1-width*width)))) * normalize[edge]
	for frame, pair := range input {
		for side, sample := range pair {
			state := &effect.state[side]
			state[0] = float32(sample)*preGain + state[0]*preFeedback
			shaped := logGain(state[0]*(1<<30), edge, shift)
			post := shaped*gain - state[1]*width - state[2]*center
			state[1], state[2] = post*center+state[2], post
			output[frame][side] = volume.Volume(post / (1 << 30))
		}

		effect.observe(output[frame])
	}
}

func (params *parameters) observe(pair mixing.StereoFrame) {
	params.pending = max(0, params.pending-1)
	if math.Abs(float64(pair[0]))+math.Abs(float64(pair[1])) > 1e-12 {
		params.pending = 32
	}
}

type paramEQ struct {
	parameters
	rate  int
	state [2][4]float32
}

func (effect *paramEQ) PositionChanged() {
	effect.state = [2][4]float32{}
	effect.pending = 0
}

func (effect *paramEQ) Process(input, output []mixing.StereoFrame, context Context) {
	if effect.rate != context.Rate {
		effect.PositionChanged()
		effect.rate = context.Rate
	}

	params := effect.values
	params[0] = min(params[0], normalized((float32(effect.rate)/3-80)/15920))
	if params[2] == 0.5 {
		copy(output, input)
		effect.pending = 0
		return
	}

	frequency := (80 + 15920*params[0]) / float32(effect.rate)
	angle := 2 * float32(math.Pi) * frequency
	sine := float32(math.Sin(float64(angle)))
	alpha := sine * float32(math.Sinh(float64((1+35*params[1])*(math.Ln2/24)*angle/sine)))
	gain := float32(math.Pow(10, float64((params[2]-0.5)*30/40)))
	denom := 1 + alpha/gain
	first := (1 + alpha*gain) / denom
	middle := -2 * float32(math.Cos(float64(angle))) / denom
	last, feedback := (1-alpha*gain)/denom, (1-alpha/gain)/denom
	for frame, pair := range input {
		for side, sample := range pair {
			state := &effect.state[side]
			result := first*float32(sample) + middle*state[0] + last*state[1] - middle*state[2] - feedback*state[3]
			*state = [4]float32{float32(sample), state[0], result, state[2]}
			output[frame][side] = volume.Volume(result)
		}

		effect.observe(output[frame])
	}
}
