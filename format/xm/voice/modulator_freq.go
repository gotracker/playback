package voice

import (
	"github.com/gotracker/playback/period"
)

// == FreqModulator ==

func (v *xmVoice[TPeriod]) SetPeriod(period TPeriod) error {
	return v.freq.SetPeriod(period)
}

func (v *xmVoice[TPeriod]) GetPeriod() TPeriod {
	return v.freq.GetPeriod()
}

func (v *xmVoice[TPeriod]) SetPeriodDelta(delta period.Delta) error {
	return v.freq.SetPeriodDelta(delta)
}

func (v *xmVoice[TPeriod]) GetPeriodDelta() period.Delta {
	return v.freq.GetPeriodDelta()
}

func (v *xmVoice[TPeriod]) SetArpeggioRatio(ratio float64) {
	v.freq.SetArpeggioRatio(ratio)
}

func (v *xmVoice[TPeriod]) SamplePitchRatio() float64 {
	return v.freq.SamplePitchRatio()
}

func (v *xmVoice[TPeriod]) ResetInstrumentAutoVibrato() error {
	return v.autoVibrato.ResetAutoVibrato()
}

func (v *xmVoice[TPeriod]) GetFinalPeriod() (TPeriod, error) {
	p, err := v.freq.GetFinalPeriod()
	if err != nil {
		return p, err
	}

	if v.IsPitchEnvelopeEnabled() {
		delta := v.GetCurrentPitchEnvelope()
		p, err = v.inst.Static.PC.AddDelta(p, delta)
		if err != nil {
			return p, err
		}
	}

	return v.autoVibrato.GetAdjustedPeriod(p)
}
