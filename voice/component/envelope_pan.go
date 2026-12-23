package component

import (
	"github.com/gotracker/playback/util"
	"github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/types"
)

func RelativePan[Pan ~uint8 | ~uint16](base, value Pan) Pan {
	pan := int(base)
	pan += (int(value) - 128) * min(pan, 256-pan) / 128
	return Pan(min(max(pan, 0), 256, int(^Pan(0))))
}

// PanEnvelope is a spatial modulation envelope
type PanEnvelope[TPanning types.Panning] struct {
	baseEnvelope[TPanning, TPanning]
}

func (e *PanEnvelope[TPanning]) Setup(settings EnvelopeSettings[TPanning, TPanning]) {
	e.updater = func(start, end TPanning, fraction float64) TPanning {
		return util.Lerp(fraction, start, end)
	}

	e.baseEnvelope.Setup(settings)
}

func trackerPan(start, end int, fraction float64) int {
	fixed := start*256 + int(fraction*float64((end-start)*256))
	return ((fixed + 512) >> 10) * 4
}

func (e *PanEnvelope[TPanning]) SetupIT(settings EnvelopeSettings[TPanning, TPanning]) {
	e.updater = func(start, end TPanning, fraction float64) TPanning {
		return TPanning(trackerPan(int(start), int(end), fraction))
	}

	e.baseEnvelope.Setup(settings)
}

func (e *PanEnvelope[TPanning]) SetupFT2(settings EnvelopeSettings[TPanning, TPanning]) {
	e.updater = func(start, end TPanning, fraction float64) TPanning {
		return TPanning(min(trackerPan(int(start), int(end), fraction), 255))
	}

	e.baseEnvelope.Setup(settings)
}

func (e PanEnvelope[TPanning]) Clone(onFinished voice.Callback) PanEnvelope[TPanning] {
	return PanEnvelope[TPanning]{e.baseEnvelope.Clone(onFinished)}
}
