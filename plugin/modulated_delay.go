package plugin

import (
	"math"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
)

type modulatedDelay struct {
	parameters
	stereo                 bool
	depthIndex, shapeIndex int
	maxDelay               float32
	rate, cursor           int
	history                [2][]float32
	dry                    [2]mixing.StereoFrame
	dryIndex               int
	taps                   [2]int
	wave                   [2]float32
}

func newModulatedDelay(name string) *modulatedDelay {
	delay := &modulatedDelay{depthIndex: 1, shapeIndex: 3, maxDelay: 20}
	delay.values = []float32{0.5, 0.1, 0.11, 1, 0.75, 124.0 / 198, 0.8}
	if name != "Chorus" {
		delay.stereo = name == "Flanger"
		delay.depthIndex, delay.shapeIndex, delay.maxDelay = 3, 1, 4
		delay.values = []float32{0.5, 1, 0.025, 1, 0.5, 49.0 / 198, 0.5}
	}

	return delay
}

func (delay *modulatedDelay) SetParameter(index int, value float32) bool {
	value = normalized(value)
	switch index {
	case delay.shapeIndex:
		value = float32(math.Round(float64(value)))
		if delay.values[index] != value {
			delay.wave = [2]float32{0, 0.5 + 0.5*value}
		}

	case 4:
		value = float32(math.Round(float64(value)*4)) / 4
	}

	return delay.parameters.SetParameter(index, value)
}

func (delay *modulatedDelay) Process(input, output []mixing.StereoFrame, context Context) {
	params := delay.values
	rate := float32(context.Rate)
	samples := params[6] * delay.maxDelay * rate / 1000
	offset := int(math.Round(float64((samples + 2) * 4096)))
	depth := params[delay.depthIndex] * samples * 2048
	feedback := (params[5]*198 - 99) / 100
	phase := int(params[4] * 4)
	triangle := params[delay.shapeIndex] < 1
	step := params[2] * 10 / rate
	if triangle {
		step *= 2
	} else {
		step = float32(math.Sin(float64(step*math.Pi))) * 2
	}

	if context.Rate != delay.rate {
		delay.rate, delay.cursor, delay.dryIndex, delay.pending = context.Rate, 0, 0, 0
		size := max(4, int(0.03*rate)+5)
		delay.history[0] = make([]float32, size)
		delay.history[1] = delay.history[0]
		if delay.stereo {
			delay.history[1] = make([]float32, size)
		}

		delay.dry = [2]mixing.StereoFrame{}
		delay.taps = [2]int{offset, offset}
		delay.wave = [2]float32{0, 0.5 + params[delay.shapeIndex]*0.5}
	}

	size := len(delay.history[0])
	for frame, pair := range input {
		read := (delay.cursor + offset/4096) % size
		dry := pair
		if delay.stereo {
			dry, delay.dry[delay.dryIndex] = delay.dry[delay.dryIndex], pair
			delay.dryIndex ^= 1
			for side, buffer := range delay.history {
				buffer[delay.cursor] = buffer[read]*feedback + float32(pair[side])
			}
		} else {
			buffer := delay.history[0]
			buffer[delay.cursor] = buffer[read]*feedback + float32(pair[0]+pair[1])*0.5
		}

		wave := delay.wave
		if triangle {
			for side := range wave {
				delay.wave[side] += step
				if delay.wave[side] > 1 {
					delay.wave[side] -= 2
				}

				wave[side] = float32(math.Abs(float64(delay.wave[side])))*2 - 1
			}
		} else {
			wave[0] += wave[1] * step
			wave[1] -= wave[0] * step
			delay.wave = wave
		}

		delay.pending = max(0, delay.pending-1)
		for side, buffer := range delay.history {
			tap := delay.taps[side]
			pos := (delay.cursor + tap/4096) % size
			value := buffer[pos] + (buffer[(pos+1)%size]-buffer[pos])*float32(tap&4095)/4096
			output[frame][side] = dry[side] + (volume.Volume(value)-dry[side])*volume.Volume(params[0])
			if math.Abs(float64(buffer[delay.cursor])) > 1e-24 {
				delay.pending = size
			}
		}

		left, right := int(wave[0]*depth), int(wave[phase&1]*depth)
		if phase == 4 {
			left = -left
		}

		if phase < 2 {
			right = -right
		}

		delay.taps = [2]int{offset + left, offset + right}
		delay.cursor = (delay.cursor + size - 1) % size
	}
}
