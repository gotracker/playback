package period

import (
	"math"

	"github.com/gotracker/playback/format/it/system"
	"github.com/gotracker/playback/period"
)

var LinearConverter period.PeriodConverter[period.Linear] = period.LinearConverter{
	System: system.ITSystem,
}

type LinearHertzConverter struct {
	HertzConverter
}

func (LinearHertzConverter) AddDelta(pitch period.Hertz, delta period.Delta) (period.Hertz, error) {
	return period.Hertz(slideLinear(int64(pitch), int64(delta), math.MaxInt32)), nil
}

func (converter LinearHertzConverter) PortaUp(pitch period.Hertz, delta period.Delta) (period.Hertz, error) {
	return converter.AddDelta(pitch, delta)
}

func (LinearHertzConverter) PortaDown(pitch period.Hertz, delta period.Delta) (period.Hertz, error) {
	return period.Hertz(slideLinear(int64(pitch), -int64(delta), math.MaxInt32)), nil
}

func (converter LinearHertzConverter) PortaToNote(pitch period.Hertz, delta period.Delta, target period.Hertz) (period.Hertz, error) {
	if pitch == 0 || target == 0 || pitch == target {
		return pitch, nil
	}

	if pitch < target {
		next, err := converter.PortaUp(pitch, delta)
		return min(target, next), err
	}

	next, err := converter.PortaDown(pitch, delta)
	return max(target, next), err
}
