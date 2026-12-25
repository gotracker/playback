package voice

import (
	"errors"
	"fmt"

	"github.com/gotracker/playback/filter"
	xmFilter "github.com/gotracker/playback/format/xm/filter"
	xmOscillator "github.com/gotracker/playback/format/xm/oscillator"
	xmPanning "github.com/gotracker/playback/format/xm/panning"
	xmVolume "github.com/gotracker/playback/format/xm/volume"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/autovibrato"
	"github.com/gotracker/playback/voice/component"
	"github.com/gotracker/playback/voice/fadeout"
)

type Period interface {
	period.Period
}

type xmVoice[TPeriod Period] struct {
	inst *instrument.Instrument[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]

	fadeoutMode fadeout.Mode
	sampleRate  frequency.Frequency

	component.KeyModulator

	stopped       bool
	voicer        component.Voicer[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume]
	amp           component.AmpModulator[xmVolume.XmVolume, xmVolume.XmVolume]
	fadeout       component.FadeoutModulator
	freq          component.FreqModulator[TPeriod]
	autoVibrato   component.AutoVibratoModulator[TPeriod]
	pan           component.PanModulator[xmPanning.Panning]
	volEnv        component.ScaledEnvelope[xmVolume.XmVolume]
	panEnv        component.PanEnvelope[xmPanning.Panning]
	vol0Opt       component.Vol0Optimization
	voiceFilter   filter.Filter
	fadeoutActive func() bool
	surround      bool
	component.SampleRamp
	scalar             scalarAttack
	cubicInterpolation bool
	resampler          *sampling.Resampler
	paula              *sampling.PaulaSettings
}

var (
	_ voice.Sampler                                                                 = (*xmVoice[period.Linear])(nil)
	_ voice.AmpModulator[xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume]   = (*xmVoice[period.Linear])(nil)
	_ voice.FadeoutModulator                                                        = (*xmVoice[period.Linear])(nil)
	_ voice.FreqModulator[period.Linear]                                            = (*xmVoice[period.Linear])(nil)
	_ voice.PanModulator[xmPanning.Panning]                                         = (*xmVoice[period.Linear])(nil)
	_ voice.VolumeEnvelope[xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume] = (*xmVoice[period.Linear])(nil)
	_ voice.PanEnvelope[xmPanning.Panning]                                          = (*xmVoice[period.Linear])(nil)
)

func New[TPeriod Period](config voice.VoiceConfig[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]) voice.RenderVoice[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning] {
	v := &xmVoice[TPeriod]{
		SampleRamp:         component.NewSampleRamp(config.IntegerMixer),
		cubicInterpolation: config.CubicInterpolation,
		resampler:          config.Resampler,
		paula:              config.Paula,
	}

	v.DisableFT2Ramping = !config.FT2VolumeRamping
	v.bindCallbacks()

	v.amp.Setup(component.AmpModulatorSettings[xmVolume.XmVolume, xmVolume.XmVolume]{
		Active:              true,
		DefaultMixingVolume: config.InitialMixing,
		DefaultVolume:       config.InitialVolume,
	})

	v.freq.Setup(component.FreqModulatorSettings[TPeriod]{
		PC: config.PC,
	})

	v.pan.Setup(component.PanModulatorSettings[xmPanning.Panning]{
		Enabled:    config.PanEnabled,
		InitialPan: config.InitialPan,
		FixedPan:   config.FixedPan,
	})

	v.vol0Opt.Setup(config.Vol0Optimization)

	return v
}

func (v *xmVoice[TPeriod]) bindCallbacks() {
	v.fadeoutActive = v.getFadeoutEnabled
	v.KeyModulator.Setup(component.KeyModulatorSettings{
		Attack:          v.doAttack,
		Release:         v.doRelease,
		DeferredAttack:  v.doDeferredAttack,
		DeferredRelease: v.doDeferredRelease,
	})
}

func (v *xmVoice[TPeriod]) RestartSampleRamp() {
	v.SampleRamp.RestartSampleRamp()
	v.scalar = scalarAttack{}
}

func (v *xmVoice[TPeriod]) doAttack() {
	v.RestartSampleRamp()
	v.vol0Opt.Reset()
	v.autoVibrato.ResetAutoVibrato()

	v.SetVolumeEnvelopePosition(0)
	v.SetPitchEnvelopePosition(0)
	v.SetPanEnvelopePosition(0)
	v.SetFilterEnvelopePosition(0)

	v.fadeout.Reset()
	v.volEnv.Attack()
	v.panEnv.Attack()
	if v.voicer != nil {
		v.voicer.Attack()
	}
}

func (v *xmVoice[TPeriod]) doRelease() {
	v.autoVibrato.Release()
	v.volEnv.Release()
	v.panEnv.Release()
	if v.voicer != nil {
		v.voicer.Release()
	}
}

func (v *xmVoice[TPeriod]) doDeferredAttack() {
	if v.voicer != nil {
		v.voicer.DeferredAttack()
	}
}

func (v *xmVoice[TPeriod]) doDeferredRelease() {
	if v.voicer != nil {
		v.voicer.DeferredRelease()
	}
}

func (v *xmVoice[TPeriod]) getFadeoutEnabled() bool {
	return v.IsKeyFadeout() || !v.IsKeyOn() && v.fadeoutMode.IsFadeoutActive(false, v.volEnv.IsEnabled(), v.volEnv.IsDone())
}

func (v *xmVoice[TPeriod]) SetPlaybackRate(outputRate frequency.Frequency) error {
	if v.voiceFilter != nil {
		v.voiceFilter.SetPlaybackRate(outputRate)
	}
	return nil
}

func (v *xmVoice[TPeriod]) Setup(inst *instrument.Instrument[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]) error {
	v.inst = inst

	switch d := inst.GetData().(type) {
	case *instrument.PCM[xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]:
		v.fadeoutMode = d.FadeOut.Mode

		v.fadeout.Setup(component.FadeoutModulatorSettings{
			Enabled:   d.FadeOut.Mode != fadeout.ModeDisabled,
			GetActive: v.fadeoutActive,
			Amount:    d.FadeOut.Amount,
		})

		volEnvSettings := component.EnvelopeSettings[xmVolume.XmVolume, int]{
			Envelope: d.VolEnv,
			Mode:     component.EnvelopeFT2Volume,
		}
		if d.VolEnvFinishFadesOut {
			volEnvSettings.OnFinished = func(v voice.Voice) {
				v.Fadeout()
			}
		}

		panSettings := component.EnvelopeSettings[xmPanning.Panning, xmPanning.Panning]{
			Envelope: d.PanEnv,
			Mode:     component.EnvelopeFT2Pan,
		}

		if v.IntegerMix() {
			v.volEnv.SetupWithSettings(volEnvSettings, 4)
			v.panEnv.SetupFT2(panSettings)
		} else {
			v.volEnv.SetupLinear(volEnvSettings, 4)
			v.panEnv.Setup(panSettings)
		}

		if err := v.amp.SetMixingVolumeOverride(d.MixingVolume); err != nil {
			return err
		}

		mixVolume := xmVolume.DefaultXmMixingVolume
		if v.IntegerMix() {
			mixVolume = xmVolume.DefaultXmVolume
		}

		var s component.Sampler[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume]
		_, fixed := v.pan.FixedPan()
		s.Setup(component.SamplerSettings[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume]{
			Sample:              d.Sample,
			DownmixToMono:       fixed,
			IntegerLinear:       v.IntegerMix(),
			CubicInterpolation:  v.cubicInterpolation,
			Resampler:           v.resampler,
			Paula:               v.paula,
			InstrumentResampler: inst.Static.Resampler,
			DefaultVolume:       inst.GetDefaultVolume(),
			MixVolume:           mixVolume,
			WholeLoop:           d.Loop,
			SustainLoop:         d.SustainLoop,
		})
		if previous, ok := v.voicer.(*component.Sampler[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume]); ok && v.IntegerMix() {
			s.SetWrappedLoopStart(previous.WrappedLoopStart())
		}

		v.voicer = &s

	default:
		return fmt.Errorf("unhandled instrument type: %T", d)
	}
	if inst == nil {
		return errors.New("instrument is nil")
	}

	v.autoVibrato.Setup(autovibrato.AutoVibratoSettings[TPeriod]{
		AutoVibratoConfig: inst.Static.AutoVibrato,
		Mode:              autovibrato.FastTracker2,
		Factory:           xmOscillator.Factory,
	})

	info := inst.GetVoiceFilterInfo()
	f, err := xmFilter.Factory(info.Name, inst.SampleRate, info.Params)
	if err != nil {
		return fmt.Errorf("filter factory(%q) error: %w", info.Name, err)
	}
	if _, macro := v.voiceFilter.(*filter.ResonantFilter); !macro || f != nil {
		v.voiceFilter = f
	}

	v.Reset()
	return nil
}

func (v *xmVoice[TPeriod]) PrepareFilterAttack(local bool) {
	if stage, ok := v.voiceFilter.(*filter.ResonantFilter); ok {
		stage.ResetHistory()
		if local {
			stage.Suspend()
		} else {
			stage.SetEnvelopeModifier(256, true)
		}
	}
}

func (v *xmVoice[TPeriod]) SetITFilterMode(highpass, extended bool) {
	if stage, ok := v.voiceFilter.(*filter.ResonantFilter); ok {
		stage.SetHighpass(highpass)
		return
	}

	v.voiceFilter = filter.NewITResonantFilter(0, 0, extended, highpass)
}

func (v *xmVoice[TPeriod]) SetITFilter(cutoff, resonance uint8, extended, trigger bool) {
	stage, ok := v.voiceFilter.(*filter.ResonantFilter)
	if !ok {
		v.voiceFilter = filter.NewITResonantFilter(cutoff, resonance, extended, false)
		stage, _ = v.voiceFilter.(*filter.ResonantFilter)
	} else {
		stage.ApplyControls(filter.ITResonantFilterParams{Cutoff: cutoff, Resonance: resonance, ExtendedFilterRange: extended})
	}

	if stage != nil {
		stage.SetEnvelopeModifier(256, trigger)
	}
}

func (v *xmVoice[TPeriod]) Reset() error {
	v.sampleRate = 0
	v.KeyModulator.Release()
	if v.stopped {
		if err := v.amp.SetActive(true); err != nil {
			return err
		}

		v.stopped = false
	}

	return errors.Join(
		v.amp.Reset(),
		v.fadeout.Reset(),
		v.freq.Reset(),
		v.autoVibrato.Reset(),
		v.pan.Reset(),
		v.volEnv.Reset(),
		v.panEnv.Reset(),
		v.vol0Opt.Reset(),
	)
}

func (v *xmVoice[TPeriod]) Stop() {
	v.stopped = true
	_ = v.amp.SetActive(false)
}

func (v xmVoice[TPeriod]) CanRestartSample() bool {
	return !v.stopped && component.SampleEnded(v.voicer) && !v.vol0Opt.IsDone() && (!v.fadeout.IsActive() || v.fadeout.GetVolume() > 0)
}

func (v xmVoice[TPeriod]) IsDone() bool {
	if v.voicer == nil || v.stopped || component.SampleEnded(v.voicer) {
		return true
	}

	if v.fadeout.IsActive() {
		return v.fadeout.GetVolume() <= 0
	}

	return v.vol0Opt.IsDone() && (!v.IntegerMix() || v.SampleEnd() != 0)
}

func (v *xmVoice[TPeriod]) SetMuted(muted bool) error {
	return v.amp.SetMuted(muted)
}

func (v xmVoice[TPeriod]) IsMuted() bool {
	return v.amp.IsMuted()
}

func (v *xmVoice[TPeriod]) Tick() error {
	if v.Cutting() {
		if v.CutCompletes() {
			v.Stop()
		}

		return nil
	}

	v.fadeout.Advance()
	v.autoVibrato.Advance()
	if v.IsVolumeEnvelopeEnabled() {
		if doneCB := v.volEnv.Advance(); doneCB != nil {
			doneCB(v)
		}
	}
	if v.IsPanEnvelopeEnabled() {
		if doneCB := v.panEnv.Advance(); doneCB != nil {
			doneCB(v)
		}
	}

	// has to be after the mod/env updates
	v.KeyModulator.DeferredUpdate()

	v.KeyModulator.Advance()
	return nil
}

func (v *xmVoice[TPeriod]) RowEnd() error {
	v.vol0Opt.ObserveVolume(v.GetFinalVolume())
	return nil
}

func (v *xmVoice[TPeriod]) Clone(bool) voice.Voice {
	return v.cloneInto(nil)
}

func (v *xmVoice[TPeriod]) CloneBackground(previous voice.Voice) voice.Voice {
	dst, _ := previous.(*xmVoice[TPeriod])
	if dst == v || dst != nil && !dst.stopped {
		dst = nil
	}

	return v.cloneInto(dst)
}

func (v *xmVoice[TPeriod]) cloneInto(vv *xmVoice[TPeriod]) *xmVoice[TPeriod] {
	if vv == nil {
		vv = new(xmVoice[TPeriod])
		vv.bindCallbacks()
	}

	previous, _ := vv.voicer.(*component.Sampler[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume])
	*vv = xmVoice[TPeriod]{
		KeyModulator:       vv.KeyModulator,
		fadeoutActive:      vv.fadeoutActive,
		SampleRamp:         v.SampleRamp,
		scalar:             v.scalar,
		sampleRate:         v.sampleRate,
		cubicInterpolation: v.cubicInterpolation,
		resampler:          v.resampler,
		paula:              v.paula,
		inst:               v.inst,
		fadeoutMode:        v.fadeoutMode,
		stopped:            v.stopped,
		amp:                v.amp.Clone(),
		freq:               v.freq.Clone(),
		autoVibrato:        v.autoVibrato.Clone(),
		pan:                v.pan.Clone(),
		surround:           v.surround,
		panEnv:             v.panEnv.Clone(nil),
		vol0Opt:            v.vol0Opt.Clone(),
	}

	vv.fadeout = v.fadeout.CloneFor(vv.fadeoutActive)
	vv.volEnv = v.volEnv.Clone(nil)

	vv.KeyModulator.CopyStateFrom(&v.KeyModulator)

	if source, ok := v.voicer.(*component.Sampler[TPeriod, xmVolume.XmVolume, xmVolume.XmVolume]); ok {
		vv.voicer = source.CloneInto(previous)
	} else if v.voicer != nil {
		vv.voicer = v.voicer.Clone()
	}

	if v.voiceFilter != nil {
		vv.voiceFilter = v.voiceFilter.Clone()
	}

	return vv
}
