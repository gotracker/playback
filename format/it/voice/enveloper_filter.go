package voice

import "github.com/gotracker/playback/filter"

func (v *itVoice[TPeriod]) PrepareFilterAttack(local bool) {
	v.localFilters = local
	if stage, ok := v.voiceFilter.(*filter.ResonantFilter); ok {
		stage.ResetHistory()
	}
}

func (v *itVoice[TPeriod]) initializeFilter() {
	stage, ok := v.voiceFilter.(*filter.ResonantFilter)
	if !ok || v.inst == nil {
		return
	}

	params, preset := v.inst.GetVoiceFilterInfo().Params.(filter.ITResonantFilterParams)
	if v.localFilters && (params.Cutoff|params.Resonance)&0x80 == 0 && !v.IsFilterEnvelopeEnabled() {
		stage.Suspend()
		return
	}

	if preset {
		stage.ApplyControls(params)
		if params.BypassOpenCutoff && stage.IsCutoffOpen() && !v.IsFilterEnvelopeEnabled() {
			stage.Suspend()
			return
		}
	}

	v.applyFilterEnvelope(true)
}

func (v *itVoice[TPeriod]) SetITFilterMode(highpass bool, extended bool) {
	if stage, ok := v.voiceFilter.(*filter.ResonantFilter); ok {
		stage.SetHighpass(highpass)
	} else {
		v.voiceFilter = filter.NewITResonantFilter(0, 0, extended, highpass)
	}
}

func (v *itVoice[TPeriod]) SetITFilter(cutoff, resonance uint8, extended, trigger bool) {
	if stage, ok := v.voiceFilter.(*filter.ResonantFilter); ok {
		stage.ApplyControls(filter.ITResonantFilterParams{Cutoff: cutoff, Resonance: resonance, ExtendedFilterRange: extended})
	} else {
		v.voiceFilter = filter.NewITResonantFilter(cutoff, resonance, extended, false)
	}

	v.applyFilterEnvelope(trigger)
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
