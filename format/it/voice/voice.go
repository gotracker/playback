package voice

import (
	"errors"
	"fmt"

	"github.com/gotracker/playback/filter"
	itFilter "github.com/gotracker/playback/format/it/filter"
	itOscillator "github.com/gotracker/playback/format/it/oscillator"
	itPanning "github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/autovibrato"
	"github.com/gotracker/playback/voice/component"
	"github.com/gotracker/playback/voice/fadeout"
	"github.com/gotracker/playback/voice/types"
)

type Period interface {
	period.Period
}

type itVoice[TPeriod Period] struct {
	inst       *instrument.Instrument[TPeriod, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]
	background bool

	pitchAndFilterEnvShared bool
	filterEnvActive         bool // if pitchAndFilterEnvShared is true, this dictates which is active initially - true=filter, false=pitch
	instrumentGain          volume.Volume
	fadeOnEnvelopeEnd       bool

	component.KeyModulator

	stopped            bool
	voicer             component.Voicer[TPeriod, itVolume.FineVolume, itVolume.Volume]
	amp                component.AmpModulator[itVolume.FineVolume, itVolume.Volume]
	fadeout            component.FadeoutModulator
	freq               component.FreqModulator[TPeriod]
	autoVibrato        component.AutoVibratoModulator[TPeriod]
	pan                component.PanModulator[itPanning.Panning]
	pitchPan           component.PitchPanModulator[itPanning.Panning]
	volEnv             component.ScaledEnvelope[itVolume.Volume]
	pitchEnv           component.ScaledEnvelope[int8]
	panEnv             component.PanEnvelope[itPanning.Panning]
	filterEnv          component.ScaledEnvelope[int8]
	vol0Opt            component.Vol0Optimization
	voiceFilter        filter.Filter
	cubicInterpolation bool

	// finals
	finalVol    volume.Volume
	finalPeriod TPeriod
	pitchRatio  float64
	finalPan    panning.Position
}

var (
	_ voice.Sampler                                                                   = (*itVoice[period.Linear])(nil)
	_ voice.AmpModulator[itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume]   = (*itVoice[period.Linear])(nil)
	_ voice.FadeoutModulator                                                          = (*itVoice[period.Linear])(nil)
	_ voice.FreqModulator[period.Linear]                                              = (*itVoice[period.Linear])(nil)
	_ voice.PanModulator[itPanning.Panning]                                           = (*itVoice[period.Linear])(nil)
	_ voice.PitchPanModulator[itPanning.Panning]                                      = (*itVoice[period.Linear])(nil)
	_ voice.VolumeEnvelope[itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume] = (*itVoice[period.Linear])(nil)
	_ voice.PitchEnvelope[period.Linear]                                              = (*itVoice[period.Linear])(nil)
	_ voice.PanEnvelope[itPanning.Panning]                                            = (*itVoice[period.Linear])(nil)
	_ voice.FilterEnvelope                                                            = (*itVoice[period.Linear])(nil)
)

func New[TPeriod Period](config voice.VoiceConfig[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]) voice.RenderVoice[TPeriod, itVolume.FineVolume, itVolume.FineVolume, itVolume.Volume, itPanning.Panning] {
	v := &itVoice[TPeriod]{
		cubicInterpolation:      config.CubicInterpolation,
		pitchAndFilterEnvShared: true,
	}

	v.KeyModulator.Setup(component.KeyModulatorSettings{
		Attack:          v.doAttack,
		Release:         v.doRelease,
		Fadeout:         v.doFadeout,
		DeferredAttack:  v.doDeferredAttack,
		DeferredRelease: v.doDeferredRelease,
	})

	v.amp.Setup(component.AmpModulatorSettings[itVolume.FineVolume, itVolume.Volume]{
		Active:              true,
		DefaultMixingVolume: config.InitialMixing,
		DefaultVolume:       config.InitialVolume,
	})

	v.freq.Setup(component.FreqModulatorSettings[TPeriod]{
		PC: config.PC,
	})

	v.pan.Setup(component.PanModulatorSettings[itPanning.Panning]{
		Enabled:    config.PanEnabled,
		InitialPan: config.InitialPan,
	})

	v.vol0Opt.Setup(config.Vol0Optimization)

	return v
}

func (v *itVoice[TPeriod]) doAttack() {
	v.vol0Opt.Reset()
	v.autoVibrato.ResetAutoVibrato()

	v.SetVolumeEnvelopePosition(0)
	v.SetPitchEnvelopePosition(0)
	v.SetPanEnvelopePosition(0)
	v.SetFilterEnvelopePosition(0)

	v.fadeout.Reset()
	v.volEnv.Attack()
	v.pitchEnv.Attack()
	v.panEnv.Attack()
	v.filterEnv.Attack()
	v.applyFilterEnvelope(true)
	if v.voicer != nil {
		v.voicer.Attack()
	}

	v.updateFinal()
}

func (v *itVoice[TPeriod]) doRelease() {
	v.volEnv.Release()
	v.pitchEnv.Release()
	v.panEnv.Release()
	v.filterEnv.Release()
	if v.voicer != nil {
		v.voicer.Release()
	}

	if !v.volEnv.IsEnabled() || v.volEnv.CanLoop() {
		v.KeyModulator.Fadeout() // triggers updateFinal
	} else {
		v.updateFinal()
	}
}

func (v *itVoice[TPeriod]) doFadeout() {
	v.updateFinal()
}

func (v *itVoice[TPeriod]) doDeferredAttack() {
	if v.voicer != nil {
		v.voicer.DeferredAttack()
	}
}

func (v *itVoice[TPeriod]) doDeferredRelease() {
	if v.voicer != nil {
		v.voicer.DeferredRelease()
	}
}

func (v *itVoice[TPeriod]) getFadeoutEnabled() bool {
	return v.IsKeyFadeout()
}

func (v *itVoice[TPeriod]) SetPlaybackRate(outputRate frequency.Frequency) error {
	if v.voiceFilter != nil {
		v.voiceFilter.SetPlaybackRate(outputRate)
	}

	return nil
}

func (v *itVoice[TPeriod]) Setup(inst *instrument.Instrument[TPeriod, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]) error {
	v.inst = inst

	v.voicer = nil
	switch d := inst.GetData().(type) {
	case *instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning]:
		v.filterEnvActive = d.PitchFiltMode
		v.fadeOnEnvelopeEnd = d.VolEnvFinishFadesOut

		v.fadeout.Setup(component.FadeoutModulatorSettings{
			Enabled:   d.FadeOut.Mode != fadeout.ModeDisabled,
			GetActive: v.getFadeoutEnabled,
			Amount:    d.FadeOut.Amount,
		})

		v.pitchPan.Setup(component.PitchPanModulatorSettings[itPanning.Panning]{
			PitchPanEnable:     d.PitchPan.Enabled,
			PitchPanCenter:     d.PitchPan.Center,
			PitchPanSeparation: d.PitchPan.Separation,
		})

		v.volEnv.Setup(d.VolEnv, 4)
		v.pitchEnv.Setup(d.PitchFiltEnv, 8)

		v.panEnv.Setup(component.EnvelopeSettings[itPanning.Panning, itPanning.Panning]{
			Envelope: d.PanEnv,
		})

		v.filterEnv.Setup(d.PitchFiltEnv, 8)

		v.instrumentGain = 1
		if gain, set := d.MixingVolume.Get(); set {
			v.instrumentGain = gain.ToVolume()
		}

		var s component.Sampler[TPeriod, itVolume.FineVolume, itVolume.Volume]
		s.Setup(component.SamplerSettings[TPeriod, itVolume.FineVolume, itVolume.Volume]{
			Sample:             d.Sample,
			CubicInterpolation: v.cubicInterpolation,
			DefaultVolume:      inst.GetDefaultVolume(),
			MixVolume:          itVolume.MaxItFineVolume,
			WholeLoop:          d.Loop,
			SustainLoop:        d.SustainLoop,
		})
		v.voicer = &s

	default:
		return fmt.Errorf("unhandled instrument type: %T", d)
	}
	if inst == nil {
		return errors.New("instrument is nil")
	}

	v.autoVibrato.Setup(autovibrato.AutoVibratoSettings[TPeriod]{
		AutoVibratoConfig: inst.Static.AutoVibrato,
		Mode:              autovibrato.ImpulseTracker,
		Factory:           itOscillator.OscillatorFactory,
	})

	info := inst.GetVoiceFilterInfo()
	current, resonant := v.voiceFilter.(*filter.ResonantFilter)
	params, valid := info.Params.(filter.ITResonantFilterParams)
	if resonant && info.Name == "itresonant" && valid {
		current.ApplyInstrument(params)
	} else if !resonant || info.Name != "" {
		f, err := itFilter.Factory(info.Name, inst.SampleRate, info.Params)
		if err != nil {
			return fmt.Errorf("filter factory(%q) error: %w",
				info.Name,
				err)
		}

		v.voiceFilter = f
	}

	v.Reset()
	return nil
}

func (v *itVoice[TPeriod]) Reset() error {
	v.KeyModulator.Release()
	v.stopped = false
	return errors.Join(
		v.amp.Reset(),
		v.fadeout.Reset(),
		v.freq.Reset(),
		v.autoVibrato.Reset(),
		v.pan.Reset(),
		v.pitchPan.Reset(),
		v.volEnv.Reset(),
		v.pitchEnv.Reset(),
		v.panEnv.Reset(),
		v.filterEnv.Reset(),
		v.vol0Opt.Reset(),
		v.updateFinal(),
	)
}

func (v *itVoice[TPeriod]) Stop() {
	v.stopped = true
	v.updateFinal()
}

func (v itVoice[TPeriod]) IsDone() bool {
	if v.voicer == nil || v.stopped || component.SampleEnded(v.voicer) {
		return true
	}

	if v.fadeout.IsActive() {
		return v.fadeout.GetVolume() <= 0
	}

	return v.vol0Opt.IsDone()
}

func (v *itVoice[TPeriod]) SetMuted(muted bool) error {
	return v.amp.SetMuted(muted)
}

func (v itVoice[TPeriod]) IsMuted() bool {
	return v.amp.IsMuted()
}

func (v *itVoice[TPeriod]) Tick() error {
	v.fadeout.Advance()
	v.autoVibrato.Advance()
	v.pitchPan.Advance()
	if v.IsVolumeEnvelopeEnabled() {
		wasDone := v.volEnv.IsDone()
		v.volEnv.Advance()
		if !wasDone && v.volEnv.IsDone() {
			if v.volEnv.GetCurrentValue() == 0 {
				v.Stop()
			} else if v.fadeOnEnvelopeEnd {
				v.Fadeout()
			}
		}
	}

	if v.IsPanEnvelopeEnabled() {
		if doneCB := v.panEnv.Advance(); doneCB != nil {
			doneCB(v)
		}
	}

	if v.IsPitchEnvelopeEnabled() {
		if doneCB := v.pitchEnv.Advance(); doneCB != nil {
			doneCB(v)
		}
	}

	if v.IsFilterEnvelopeEnabled() {
		if doneCB := v.filterEnv.Advance(); doneCB != nil {
			doneCB(v)
		}
	}

	if v.IsFilterEnvelopeEnabled() {
		v.applyFilterEnvelope(false)
	}

	// has to be after the mod/env updates
	v.KeyModulator.DeferredUpdate()

	v.KeyModulator.Advance()

	return v.updateFinal()
}

func (v *itVoice[TPeriod]) RowEnd() error {
	v.vol0Opt.ObserveVolume(v.GetFinalVolume())
	return nil
}

func (v *itVoice[TPeriod]) Clone(background bool) voice.Voice {
	vv := itVoice[TPeriod]{
		cubicInterpolation:      v.cubicInterpolation,
		inst:                    v.inst,
		background:              background,
		pitchAndFilterEnvShared: v.pitchAndFilterEnvShared,
		filterEnvActive:         v.filterEnvActive,
		instrumentGain:          v.instrumentGain,
		fadeOnEnvelopeEnd:       v.fadeOnEnvelopeEnd,
		stopped:                 v.stopped,
		amp:                     v.amp.Clone(),
		finalVol:                v.finalVol,
		finalPan:                v.finalPan,
		finalPeriod:             v.finalPeriod,
		pitchRatio:              v.pitchRatio,
		freq:                    v.freq.Clone(),
		autoVibrato:             v.autoVibrato.Clone(),
		pan:                     v.pan.Clone(),
		pitchPan:                v.pitchPan.Clone(),
		pitchEnv:                v.pitchEnv.Clone(nil),
		panEnv:                  v.panEnv.Clone(nil),
		filterEnv:               v.filterEnv.Clone(nil),
		vol0Opt:                 v.vol0Opt.Clone(),
	}

	vv.fadeout = v.fadeout.CloneFor(vv.getFadeoutEnabled)
	vv.volEnv = v.volEnv.Clone(nil)

	vv.KeyModulator = v.KeyModulator.Clone(component.KeyModulatorSettings{
		Attack:          vv.doAttack,
		Release:         vv.doRelease,
		Fadeout:         vv.doFadeout,
		DeferredAttack:  vv.doDeferredAttack,
		DeferredRelease: vv.doDeferredRelease,
	})

	if v.voicer != nil {
		vv.voicer = v.voicer.Clone()
	}

	if v.voiceFilter != nil {
		vv.voiceFilter = v.voiceFilter.Clone()
	}

	if background && vv.pan.GetPanDelta() != 0 {
		vv.pan.SetPanDelta(0)
		vv.updateFinalPan()
	}

	return &vv
}

func (v *itVoice[TPeriod]) RefreshFinal() error {
	return v.updateFinal()
}

func (v *itVoice[TPeriod]) updateFinal() error {
	if v.IsDone() {
		v.finalVol = 0
		return nil
	}

	// volume
	vol := v.amp.GetFinalVolume()
	volEnv := volume.Volume(v.volEnv.AppliedValue(256)) / 256
	fadeVol := v.fadeout.GetFinalVolume()

	v.finalVol = vol * v.instrumentGain * volEnv * fadeVol

	// period
	p, err := v.freq.GetFinalPeriod()
	if err != nil {
		return err
	}

	v.finalPeriod, v.pitchRatio, err = v.autoVibrato.AdjustITPitch(v.applyPitchEnvelope(p))
	if err != nil {
		return err
	}

	// panning
	v.updateFinalPan()
	return nil
}

func (v *itVoice[TPeriod]) updateFinalPan() {
	pan := v.pitchPan.GetSeparatedPan(v.pan.GetPan())
	pan = component.RelativePan(pan, v.GetCurrentPanEnvelope())
	v.finalPan = types.AddPanningDelta(pan, v.pan.GetPanDelta()).ToPosition()
}
