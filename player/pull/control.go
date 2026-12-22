package pull

import "github.com/gotracker/playback/mixing/volume"

type control struct {
	value     float64
	step      float64
	target    float64
	remaining uint32
}

func (param *control) set(command Command) {
	param.target = float64(command.Value)
	param.remaining = command.RampFrames
	if param.remaining == 0 {
		param.value = param.target
	} else {
		param.step = (param.target - param.value) / float64(param.remaining)
	}
}

func (param *control) advance() volume.Volume {
	if param.remaining != 0 {
		param.remaining--
		if param.remaining == 0 {
			param.value = param.target
		} else {
			param.value += param.step
		}
	}

	return volume.Volume(param.value)
}
