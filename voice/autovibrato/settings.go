package autovibrato

import (
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/voice/oscillator"
	"github.com/gotracker/playback/voice/types"
)

type Mode uint8

const (
	Default Mode = iota
	ImpulseTracker
	FastTracker2
	ModPlug
)

type AutoVibratoSettings[TPeriod types.Period] struct {
	AutoVibratoConfig[TPeriod]
	SampleRate frequency.Frequency
	Mode       Mode
	Factory    func(string) (oscillator.Oscillator, error)
}
