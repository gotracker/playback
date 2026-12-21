package autovibrato

import (
	"github.com/gotracker/playback/voice/oscillator"
	"github.com/gotracker/playback/voice/types"
)

type Mode uint8

const (
	Default Mode = iota
	ImpulseTracker
	FastTracker2
)

type AutoVibratoSettings[TPeriod types.Period] struct {
	AutoVibratoConfig[TPeriod]
	Mode    Mode
	Factory func(string) (oscillator.Oscillator, error)
}
