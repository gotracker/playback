package voice

import (
	"github.com/gotracker/playback/period"
)

// == FreqModulator ==

func (v *itVoice[TPeriod]) SetPeriod(period TPeriod) error {
	if period.IsInvalid() {
		return nil
	}
	return v.freq.SetPeriod(period)
}

func (v itVoice[TPeriod]) GetPeriod() TPeriod {
	return v.freq.GetPeriod()
}

func (v *itVoice[TPeriod]) SetPeriodDelta(delta period.Delta) error {
	v.vibrato = false
	return v.freq.SetPeriodDelta(delta)
}

func (v *itVoice[TPeriod]) SetVibratoDelta(delta period.Delta) error {
	v.vibrato = true
	return v.freq.SetPeriodDelta(delta)
}

func (v itVoice[TPeriod]) GetPeriodDelta() period.Delta {
	return v.freq.GetPeriodDelta()
}

func (v itVoice[TPeriod]) GetFinalPeriod() (TPeriod, error) {
	return v.finalPeriod, nil
}

func (v *itVoice[TPeriod]) SetArpeggioRatio(ratio float64) {
	v.freq.SetArpeggioRatio(ratio)
}

func (v *itVoice[TPeriod]) SamplePitchRatio() float64 {
	if v.pitchRatio == 0 {
		return v.freq.SamplePitchRatio()
	}

	return v.pitchRatio * v.freq.SamplePitchRatio()
}
