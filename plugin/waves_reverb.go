package plugin

import (
	"math"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
)

type wavesReverb struct {
	parameters
	rate, combPos, passPos int
	delay                  [6]int

	// OpenMPT's WavesReverb wraps long delays at these fixed buffer sizes.
	// Growing the buffers at high sample rates would change reflection timing.
	comb [4096][4]float32
	pass [1024][4]float32
}

func (effect *wavesReverb) resume(rate int) {
	*effect = wavesReverb{
		rate: rate,
		parameters: parameters{
			values: effect.values,
		},
	}

	round := func(samples float32) int { return int(math.Round(float64(samples))) }
	base := [4]int{round(float32(rate) * 0.045)}
	for index := 1; index < 4; index++ {
		base[index] = round(float32(base[index-1]) * 1.18920707)
	}

	for side := range 2 {
		pass := round(float32(base[side]+base[side+2]) * 0.11546667)
		effect.delay[side*2], effect.delay[side*2+1], effect.delay[4+side] = base[side]-pass, base[side+2]-pass, pass
	}
}

func (effect *wavesReverb) coefficients() (coeff [10]float32, dry, wet float32) {
	params := effect.values
	decay := -3000 / (float64(effect.rate) * float64(0.001+2999.999*params[2]))
	high := decay * (1/float64(0.001+params[3]*0.998) - 1)
	var sum float64
	for side := range 2 {
		coeff[side] = float32(math.Pow(10, float64(effect.delay[4+side])*decay))
	}

	for line := range 4 {
		tap, pass := effect.delay[line], effect.delay[4+line/2]
		gain := math.Pow(10, float64(tap)*decay)
		damping := (1 - math.Pow(10, float64(tap+pass)*high)) * 0.5
		loop := gain * float64(coeff[line/2])
		scale := loop*(((loop+1)*loop+1)*loop+1) + 1
		sum += scale * scale
		coeff[2+line*2], coeff[3+line*2] = float32(gain*(1-damping)), float32(gain*damping)
	}

	input := math.Pow(10, float64(params[0]*96-96)*0.05)
	mix := math.Pow(10, float64(params[1]*96-96)*0.1)
	return coeff, float32(math.Sqrt(1-mix) * input), float32(math.Sqrt(mix) * (4 / math.Sqrt(sum) * input))
}

func (effect *wavesReverb) Process(input, output []mixing.StereoFrame, context Context) {
	if effect.rate != context.Rate {
		effect.resume(context.Rate)
	}

	coeff, dry, wet := effect.coefficients()
	var previous [4]float32
	for line := range previous {
		previous[line] = effect.comb[(effect.delay[line]+effect.combPos+1)&4095][line]
	}

	const factor = 0.61803401
	for frame, pair := range input {
		left, right := float32(pair[0])+1e-30, float32(pair[1])+1e-30
		var current [4]float32
		for side := range 2 {
			line := side * 2
			first := &effect.comb[(effect.delay[line]+effect.combPos)&4095][line]
			second := &effect.comb[(effect.delay[line+1]+effect.combPos)&4095][line+1]
			pass := &effect.pass[(effect.delay[4+side]+effect.passPos)&1023]
			upper := *second*factor + pass[line]*coeff[side]
			lower := pass[line+1]*coeff[side] - *first*factor
			effect.pass[effect.passPos][line] = lower*factor + *first
			effect.pass[effect.passPos][line+1] = *second - upper*factor
			*first, *second = upper, lower
			current[line], current[line+1] = upper, lower
		}

		output[frame] = mixing.StereoFrame{volume.Volume(left*dry + current[0] + current[2]), volume.Volume(right*dry + current[1] + current[3])}
		send := [4]float32{left * wet, right * wet, -right * wet, left * wet}
		for line := range current {
			effect.comb[effect.combPos][line] = current[line]*coeff[2+line*2] + previous[line]*coeff[3+line*2] + send[line]
		}

		previous = current
		effect.combPos, effect.passPos = (effect.combPos-1)&4095, (effect.passPos-1)&1023
		effect.pending = max(0, effect.pending-1)
		if pair != (mixing.StereoFrame{}) {
			effect.pending = int(float32(effect.rate) * (0.15 + effect.values[2]*6))
		}
	}
}
