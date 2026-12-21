package plugin

import (
	"math"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
)

type trackerEcho struct {
	sym                   bool
	controls              []byte
	history               []mixing.StereoFrame
	cursor, rate, pending int
}

func newTrackerEcho(sym bool, data []byte) *trackerEcho {
	effect := &trackerEcho{sym: sym, controls: []byte{80, 150, 80, 255}}
	if sym {
		effect.controls = []byte{0, 4, 1}
	}

	if len(data) == 4+len(effect.controls) && string(data[:4]) == "Echo" {
		copy(effect.controls, data[4:])
		if sym {
			for index, value := range effect.controls {
				effect.SetParameter(index, float32(value)/127)
			}
		}
	} else {
		restoreParameters(effect, len(effect.controls), data)
	}

	return effect
}

func (effect *trackerEcho) SetParameter(index int, value float32) bool {
	if index < 0 || index >= len(effect.controls) {
		return false
	}

	scale := float32(255)
	if effect.sym {
		scale = 127
	}

	setting := byte(math.Round(float64(normalized(value) * scale)))
	if effect.sym && index == 0 && setting > 4 {
		setting = 0
	}

	effect.controls[index] = setting
	return true
}

func (effect *trackerEcho) PendingFrames() int {
	if effect.sym && effect.controls[0] == 0 {
		return 0
	}

	return effect.pending
}

func (effect *trackerEcho) store(pair mixing.StereoFrame, delay int) {
	effect.pending = max(0, effect.pending-1)
	for side := range pair {
		if math.Abs(float64(pair[side])) < 1e-24 {
			pair[side] = 0
		}
	}

	if pair != (mixing.StereoFrame{}) {
		effect.pending = max(effect.pending, delay)
	}

	effect.history[effect.cursor] = pair
	effect.cursor++
}

func (effect *trackerEcho) Process(input, output []mixing.StereoFrame, context Context) {
	if effect.rate != context.Rate {
		effect.rate, effect.cursor, effect.pending, effect.history = context.Rate, 0, 0, nil
	}

	if effect.sym {
		effect.symEcho(input, output, context)
		return
	}

	params := effect.controls
	units := int(params[0])
	if units == 0 {
		units = 167
	}

	delay := (units*context.Rate + 250) / 500
	if effect.history == nil {
		effect.history = make([]mixing.StereoFrame, max(1, delay, context.Rate/2+context.Rate/64))
	}

	feedback, mix, cross := volume.Volume(params[1])/256, volume.Volume(params[2])/256, volume.Volume(params[3])/256
	direct, other := (1-cross)*(1-feedback), cross*(1-feedback)
	sameReturn, crossReturn := (cross-1)*feedback, cross*feedback
	for frame, pair := range input {
		if effect.cursor == len(effect.history) {
			effect.cursor = 0
		}

		tap := effect.history[(effect.cursor+len(effect.history)-delay)%len(effect.history)]
		var next mixing.StereoFrame
		for side, sample := range pair {
			next[side] = sample*direct + pair[1-side]*other + tap[side]*sameReturn + tap[1-side]*crossReturn
			output[frame][side] = sample*(1-mix) + tap[side]*mix
		}

		effect.store(next, delay)
	}
}

func (effect *trackerEcho) symEcho(input, output []mixing.StereoFrame, context Context) {
	mode := effect.controls[0]
	if mode == 0 {
		copy(output, input)
		return
	}

	tick := context.TickFrames
	if tick <= 0 {
		tick = context.Rate * 5 / (2 * max(1, context.BPM))
	}

	delay := max(1, tick*int(effect.controls[1]))
	if delay > len(effect.history) {
		effect.history = append(effect.history, make([]mixing.StereoFrame, delay-len(effect.history))...)
	}

	feedback := volume.Volume(math.Ldexp(1, -int(effect.controls[2])))
	if mode == 3 {
		feedback = 1 - feedback*0.5
	}

	for frame, pair := range input {
		if effect.cursor >= delay {
			effect.cursor = 0
		}

		tap := effect.history[effect.cursor]
		wet := mixing.StereoFrame{pair[0] + tap[0], pair[1] + tap[1]}
		output[frame] = wet
		switch mode {
		case 2, 3:
			wet[0], wet[1] = wet[1], wet[0]
		case 4:
			wet[0] = tap[0] + (pair[0]+pair[1])*0.5
			wet[1] = wet[0]
		}

		tail := delay
		if feedback == 1 && pair == (mixing.StereoFrame{}) {
			tail = 0
		}

		effect.store(mixing.StereoFrame{wet[0] * feedback, wet[1] * feedback}, tail)
	}
}
