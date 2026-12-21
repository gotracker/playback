package voice

import "github.com/gotracker/playback/filter"

func (v *itVoice[TPeriod]) SetITFilter(cutoff, resonance uint8, extended bool) {
	if stage, ok := v.voiceFilter.(*filter.ResonantFilter); ok {
		stage.ApplyInstrument(filter.ITResonantFilterParams{Cutoff: cutoff, Resonance: resonance, ExtendedFilterRange: extended})
	} else {
		v.voiceFilter = filter.NewITResonantFilter(cutoff, resonance, extended, false)
	}

	v.applyFilterEnvelope(false)
}

func (v *itVoice[TPeriod]) applyFilterEnvelope(trigger bool) {
	stage, ok := v.voiceFilter.(*filter.ResonantFilter)
	if !ok {
		return
	}

	modifier := 256
	if v.IsFilterEnvelopeEnabled() {
		modifier = v.filterEnv.AppliedValue(256)
	}

	stage.SetEnvelopeModifier(modifier, trigger)
}

// == FilterEnveloper ==

func (v *itVoice[TPeriod]) EnableFilterEnvelope(enabled bool) error {
	if v.pitchAndFilterEnvShared && !v.filterEnvActive {
		return nil
	}

	if err := v.filterEnv.SetEnabled(enabled); err != nil {
		return err
	}

	if enabled {
		v.applyFilterEnvelope(false)
	}

	return nil
}

func (v itVoice[TPeriod]) IsFilterEnvelopeEnabled() bool {
	if v.pitchAndFilterEnvShared && !v.filterEnvActive {
		return false
	}

	return v.filterEnv.IsEnabled()
}

func (v itVoice[TPeriod]) GetCurrentFilterEnvelope() uint8 {
	return uint8(32 + v.filterEnv.AppliedValue(0)/8)
}

func (v *itVoice[TPeriod]) SetFilterEnvelopePosition(pos int) error {
	if !v.pitchAndFilterEnvShared || v.filterEnvActive {
		doneCB, err := v.filterEnv.SetEnvelopePosition(pos)
		if err != nil {
			return err
		}

		if doneCB != nil {
			doneCB(v)
		}
	}

	return nil
}

func (v itVoice[TPeriod]) GetFilterEnvelopePosition() int {
	return v.filterEnv.GetEnvelopePosition()
}
