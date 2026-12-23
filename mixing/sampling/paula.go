package sampling

import (
	"math"
	"math/cmplx"
	"sync"

	"github.com/gotracker/playback/mixing/volume"
	"gonum.org/v1/gonum/dsp/fourier"
)

type PaulaModel uint8

const (
	PaulaOff PaulaModel = iota
	PaulaA500
	PaulaA1200
	PaulaUnfiltered
	PaulaAuto
	PaulaDesktop = PaulaA1200
)

const PaulaClockHz = 3546895
const blepSize = 2048

type PaulaSettings struct {
	Model PaulaModel
	Rate  int
	LED   bool
}

type blepTable [blepSize]int32

func minimumPhase(beta float64) []float64 {
	const padding = blepSize * 8
	const cutoff = 42000.0 / PaulaClockHz
	fft := fourier.NewCmplxFFT(padding)
	data := make([]complex128, padding)
	norm := besselZero(beta)
	for index := range blepSize {
		position := float64(index - blepSize/2)
		value := 1.0
		if position != 0 {
			angle := position * (math.Pi * cutoff)
			value = math.Sin(angle) * besselZero(beta*math.Sqrt(1-position*position/(blepSize*blepSize/4))) / (norm * angle)
		}

		data[index] = complex(value*cutoff, 0)
	}

	fft.Coefficients(data, data)
	for index, value := range data {
		data[index] = complex(math.Log(cmplx.Abs(value)), 0)
	}

	fft.Sequence(data, data)
	for index := range data {
		data[index] /= padding
	}

	for index := 1; index < padding/2; index++ {
		data[index] *= 2
		data[index+padding/2] = 0
	}

	fft.Coefficients(data, data)
	for index, value := range data {
		data[index] = cmplx.Exp(value)
	}

	fft.Sequence(data, data)
	result := make([]float64, blepSize)
	for index := range result {
		result[index] = real(data[index]) / padding
	}

	return result
}

func paulaFilter(input []float64, frequency float64, led bool) []float64 {
	gain := 1 / (1 + PaulaClockHz/(2*math.Pi*frequency))
	feed1, feed2, feedback1, feedback2 := 0.0, 0.0, gain-1, 0.0
	if led {
		warp := 1 / math.Tan(math.Pi*frequency/PaulaClockHz)
		damping := math.Sqrt2 * math.Pow(10, 0.7/20) * warp
		gain = 1 / (warp*warp + damping + 1)
		feed1, feed2 = 2*gain, gain
		feedback1, feedback2 = (2-2*warp*warp)*gain, (warp*warp-damping+1)*gain
	}

	result := make([]float64, len(input))
	var prev, older, last, prior float64
	for index := -10000; index < len(input); index++ {
		value := input[max(0, index)]
		filtered := gain*value + feed1*prev + feed2*older - feedback1*last - feedback2*prior
		older, prev, prior, last = prev, value, last, filtered
		if index >= 0 {
			result[index] = filtered
		}
	}

	return result
}

var blepTables = sync.OnceValue(func() *[5]blepTable {
	base := minimumPhase(9)
	older := paulaFilter(minimumPhase(8), 4900, false)
	newer := paulaFilter(base, 32000, false)
	tables := new([5]blepTable)
	for model, response := range [][]float64{older, paulaFilter(older, 3275, true), newer, paulaFilter(newer, 3275, true), base} {
		var integral float64
		for _, value := range response {
			integral -= value
		}

		for index, value := range response {
			integral += value
			response[index] = integral
		}

		scale := (1 << 17) / (response[blepSize-1] - response[0])
		for index, value := range response {
			tables[model][index] = -int32(math.Round(value * scale))
		}
	}

	return tables
})

func (settings PaulaSettings) table() *blepTable {
	index := 2
	switch settings.Model {
	case PaulaA500:
		index = 0
	case PaulaUnfiltered:
		return &blepTables()[4]
	}

	if settings.LED {
		index++
	}

	return &blepTables()[index]
}

type paulaStep struct {
	level int32
	at    uint32
}

type Paula struct {
	rate, steps      int
	fraction         Increment
	remainder, clock uint32
	level            int32
	first, count     int
	history          [128]paulaStep
}

func (state *Paula) Reset() { *state = Paula{} }

func (state *Paula) input(level int32) {
	if state.level == level {
		return
	}

	state.first = (state.first - 1) & 127
	state.count = min(state.count+1, len(state.history))
	state.history[state.first] = paulaStep{level - state.level, state.clock}
	state.level = level
}

func (state *Paula) Sample(settings PaulaSettings, pos Pos, length int, read func(int) volume.Matrix) volume.Volume {
	if settings.Rate <= 0 || settings.Model == PaulaOff {
		return read(0).Get(0)
	}

	if state.rate != settings.Rate {
		clocks := float64(PaulaClockHz) / float64(settings.Rate)
		steps := int(clocks / 4)
		*state = Paula{rate: settings.Rate, steps: steps, fraction: NewIncrement(clocks - float64(steps*4))}
	}

	phase := Increment(pos.Phase())
	step := pos.increment
	if pos.reverse {
		step = -step
	}

	next := pos.Pos + int((phase+step)>>32)
	if length > 0 && (next > length || next < 0) {
		step = 0
	}

	substep := step / Increment(max(state.steps, 1))
	remaining := state.fraction + Increment(state.remainder)
	state.remainder = uint32(remaining)
	previous := -1 << 31
	for index := 0; index <= state.steps; index++ {
		cycles := uint32(4)
		if index == state.steps {
			cycles = uint32(remaining >> 32)
			if cycles == 0 {
				break
			}
		}

		offset := int(phase >> 32)
		if offset != previous {
			frame := read(offset)
			var mono int32
			for channel := range frame.Channels {
				mono += int32(max(-32768, min(32767, frame.Get(channel)*32768)))
			}

			state.input(mono / (4 * max(1, int32(frame.Channels))))
			previous = offset
		}

		state.clock += cycles
		phase += substep
	}

	table := settings.table()
	output := state.level << 17
	for index := range state.count {
		change := state.history[(state.first+index)&127]
		age := state.clock - change.at
		if age >= blepSize {
			state.count = index
			break
		}

		output -= table[age] * change.level
	}

	return volume.Volume(output/(1<<15)) / 32768
}
