package plugin

import (
	"encoding/binary"
	"math"
	"math/rand/v2"

	"github.com/gotracker/playback/mixing"
)

type lfo struct {
	parameters
	phase, held, next float64
	output            uint32
	cc                bool
	last              byte
	initial, random   rand.PCG
}

func newLFO(data []byte) *lfo {
	control := &lfo{parameters: parameters{values: []float32{0.5, 0.5, 0.290241, 0, 0, 0, 0, 0, 0}}, last: 255}
	control.initial = *rand.NewPCG(rand.Uint64(), rand.Uint64())
	control.random = control.initial
	control.randomize()
	var state [33]byte
	copy(state[:], data)
	if string(state[:4]) != "LFO " || binary.LittleEndian.Uint32(state[4:]) != 0 {
		return control
	}

	for index := range 3 {
		control.SetParameter(index, math.Float32frombits(binary.LittleEndian.Uint32(state[8+4*index:])))
	}

	if wave := binary.LittleEndian.Uint32(state[20:]); wave < 6 {
		control.values[4] = float32(wave) / 32
	}

	control.output = binary.LittleEndian.Uint32(state[24:])
	for offset, index := range []int{3, 5, 6, -1, 7} {
		if index >= 0 && state[28+offset] != 0 {
			control.values[index] = 1
		}
	}

	control.cc = state[31] != 0
	return control
}

func (control *lfo) RestoreRandomSeed(source any) {
	if original, ok := source.(*lfo); ok {
		control.initial, control.random = original.initial, original.initial
		control.next = 0
		control.randomize()
	}
}

func (control *lfo) randomize() {
	control.held, control.next = control.next, float64(int32(control.random.Uint64()>>32))/(-1<<31)
}

func (control *lfo) SetParameter(index int, value float32) bool {
	if !control.parameters.SetParameter(index, value) {
		return false
	}

	if index == 8 {
		control.phase = float64(control.values[8])
		if control.phase == 0 {
			control.randomize()
		}
	}

	return true
}

func (control *lfo) frequency(bpm float64) float64 {
	rate := 0.25 * (math.Exp2(float64(control.values[2])*8) - 1)
	if control.values[3] < 0.5 {
		return rate
	}

	if rate <= 0.00045 {
		return 0
	}

	exponent := math.Log2(rate)
	base := math.Floor(exponent)
	part := exponent - base
	multiple := 1.0
	switch {
	case part >= 0.792481250360578:
		multiple = 2
	case part >= 0.5:
		multiple = 1.5
	case part >= 0.207518749639422:
		multiple = 4.0 / 3
	}

	return math.Exp2(base) * multiple * bpm / 120
}

func (control *lfo) Process(input, output []mixing.StereoFrame, context Context) {
	copy(output, input)
	params := control.values
	if params[6] >= 0.5 {
		return
	}

	wave := min(5, int(math.Round(float64(params[4]*32))))
	if params[7] >= 0.5 {
		control.phase = min(1, control.phase)
	} else if control.phase >= 1 {
		control.phase -= math.Floor(control.phase)
		if wave >= 4 {
			control.randomize()
		}
	}

	phase := control.phase
	var value float64
	switch wave {
	case 0:
		value = math.Sin(phase * 2 * math.Pi)
	case 1:
		value = 1 - 4*math.Abs(phase-0.5)
	case 2:
		value = 2*phase - 1
	case 3:
		value = -1
		if phase >= 0.5 {
			value = 1
		}

	case 4:
		value = control.held
	case 5:
		blend := phase * phase * phase * (phase*(phase*6-15) + 10)
		value = control.next*blend + control.held*(1-blend)
	}

	if params[5] >= 0.5 {
		value = -value
	}

	value = max(0, min(1, value*float64(params[0])+float64(params[1])))
	if context.Target != nil {
		if control.cc {
			cc := byte(math.Round(value * 127))
			if control.last != cc {
				control.last = cc
				context.Target.SendMIDI([3]byte{0xb0 | byte(control.output>>8)&15, byte(control.output) & 127, cc})
			}
		} else {
			context.Target.SetParameter(int(control.output), float32(value))
		}
	}

	bpm := context.ExternalBPM
	if bpm == 0 {
		bpm = float64(context.BPM)
	}

	control.phase += control.frequency(bpm) / float64(context.Rate) * float64(len(input))
}
