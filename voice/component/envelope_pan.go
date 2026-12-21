package component

import (
	"github.com/gotracker/playback/util"
	"github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/types"
)

func RelativePan[Pan ~uint8](base, value Pan) Pan {
	pan := int(base)
	pan += (int(value) - 128) * min(pan, 256-pan) / 128
	return Pan(min(max(pan, 0), 255))
}

// PanEnvelope is a spatial modulation envelope
type PanEnvelope[TPanning types.Panning] struct {
	baseEnvelope[TPanning, TPanning]
}

func (e *PanEnvelope[TPanning]) Setup(settings EnvelopeSettings[TPanning, TPanning]) {
	e.baseEnvelope.Setup(settings, e.calc)
}

func (e PanEnvelope[TPanning]) Clone(onFinished voice.Callback) PanEnvelope[TPanning] {
	var m PanEnvelope[TPanning]
	m.baseEnvelope = e.baseEnvelope.Clone(m.calc, onFinished)
	return m
}

func (e *PanEnvelope[TPanning]) calc(y0, y1 TPanning, t float64) TPanning {
	return util.Lerp(t, y0, y1)
}
