package voice

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"

	"github.com/gotracker/playback/filter"
	itFilter "github.com/gotracker/playback/format/it/filter"
	itOscillator "github.com/gotracker/playback/format/it/oscillator"
	itPanning "github.com/gotracker/playback/format/it/panning"
	itPeriod "github.com/gotracker/playback/format/it/period"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	oscillatorImpl "github.com/gotracker/playback/oscillator"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/autovibrato"
	"github.com/gotracker/playback/voice/component"
	"github.com/gotracker/playback/voice/fadeout"
	"github.com/gotracker/playback/voice/oscillator"
	"github.com/gotracker/playback/voice/types"
	"github.com/heucuva/optional"
)

type Period interface {
	period.Period
}

type envelopePositions struct {
	volume, pan, pitch, filter int
}

type itVoice[TPeriod Period] struct {
	inst       *instrument.Instrument[TPeriod, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]
	background bool

	pitchAndFilterEnvShared bool
	filterEnvActive         bool // if pitchAndFilterEnvShared is true, this dictates which is active initially - true=filter, false=pitch
	instrumentGain          volume.Volume
	swingBase               optional.Value[itVolume.Volume]
	volumeSwing             volume.Volume
	panSwing                types.PanDelta
	panEnabled              bool
	random                  rand.PCG
	initialRandom           rand.PCG
	vibratoRandom           rand.PCG
	vibratoFactory          func(string) (oscillator.Oscillator, error)
	fadeOnEnvelopeEnd       bool

	component.KeyModulator

	fadeoutActive      func() bool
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
	shiftPitch         pitchEnvelope[TPeriod]
	panEnv             component.PanEnvelope[itPanning.Panning]
	filterEnv          component.ScaledEnvelope[int8]
	carry              envelopePositions
	vol0Opt            component.Vol0Optimization
	voiceFilter        filter.Filter
	localFilters       bool
	cubicInterpolation bool
	integerMixer       bool
	originalMix        bool
	resampler          *sampling.Resampler
	paula              *sampling.PaulaSettings

	// finals
	gain        gainRamp
	cutRamp     bool
	finalVol    volume.Volume
	finalPeriod TPeriod
	pitchRatio  float64
	microTuning int
	tuningRatio float64
	vibrato     bool
	finalPan    panning.Position
	surround    bool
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
		shiftPitch:              pitchEnvelopeFor(config.PC),
		cubicInterpolation:      config.CubicInterpolation,
		integerMixer:            config.IntegerMixer,
		originalMix:             config.OriginalMix,
		resampler:               config.Resampler,
		paula:                   config.Paula,
		pitchAndFilterEnvShared: true,
		panEnabled:              config.PanEnabled,
		random:                  *rand.NewPCG(rand.Uint64(), rand.Uint64()),
	}

	v.initialRandom = v.random
	v.vibratoRandom = v.initialRandom
	v.bindCallbacks()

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
		FixedPan:   config.FixedPan,
	})

	v.vol0Opt.Setup(config.Vol0Optimization)

	return v
}

func (v *itVoice[TPeriod]) RestoreRandomSeed(source any) {
	if original, ok := source.(*itVoice[TPeriod]); ok {
		v.initialRandom, v.random = original.initialRandom, original.initialRandom
		v.vibratoRandom = v.initialRandom
	}
}

func (v *itVoice[TPeriod]) sampleOscillator(name string) (oscillator.Oscillator, error) {
	if name != "autovibrato" {
		return itOscillator.OscillatorFactory(name)
	}

	return oscillatorImpl.NewSeededImpulseOscillator(1, v.vibratoRandom.Uint64(), v.vibratoRandom.Uint64()), nil
}

func (v *itVoice[TPeriod]) bindCallbacks() {
	v.vibratoFactory = v.sampleOscillator
	v.fadeoutActive = v.getFadeoutEnabled
	v.KeyModulator.Setup(component.KeyModulatorSettings{
		Attack:          v.doAttack,
		Release:         v.doRelease,
		Fadeout:         v.doFadeout,
		DeferredAttack:  v.doDeferredAttack,
		DeferredRelease: v.doDeferredRelease,
	})
}

func (v *itVoice[TPeriod]) PrepareEnvelopeCarry() {
	if v.inst != nil && v.inst.Static.ResetCarryOnRelease && (!v.IsKeyOn() || v.IsKeyFadeout()) {
		v.carry = envelopePositions{}
		return
	}

	v.carry = envelopePositions{
		volume: v.volEnv.GetEnvelopePosition(),
		pan:    v.panEnv.GetEnvelopePosition(),
		pitch:  v.pitchEnv.GetEnvelopePosition(),
		filter: v.filterEnv.GetEnvelopePosition(),
	}
}

func (v *itVoice[TPeriod]) PrepareVolumeSwing(level itVolume.Volume) {
	v.swingBase.Set(level)
}

func (v *itVoice[TPeriod]) randomizeNote() {
	v.volumeSwing, v.panSwing = 0, 0
	if v.inst == nil {
		return
	}

	if amount := int(v.inst.Static.VolumeVariation); amount != 0 {
		draw := int(int8(v.random.Uint64() >> 56))
		base := int(v.instrumentGain * 64)
		if v.inst.Static.LegacySwing {
			level, set := v.swingBase.Get()
			if !set {
				level = v.amp.GetVolume()
			}

			base = int(level.ToVolume() * 128)
		}

		delta := (draw*amount/64 + 1) * base / 199
		if v.inst.Static.LegacySwing {
			v.volumeSwing = volume.Volume(delta) / 256
		} else {
			v.volumeSwing = volume.Volume(min(max(base+delta, 0), 64))/64 - v.instrumentGain
		}
	}

	if amount := int(v.inst.Static.PanVariation); v.panEnabled && amount != 0 {
		draw := int(int8(v.random.Uint64() >> 56))
		v.panSwing = types.PanDelta(draw * amount * 4 / 128)
	}
}

func (v *itVoice[TPeriod]) doAttack() {
	v.gain = gainRamp{}
	v.cutRamp = false
	v.vol0Opt.Reset()
	v.autoVibrato.ResetAutoVibrato()
	v.randomizeNote()
	v.swingBase.Reset()

	v.fadeout.Reset()
	v.volEnv.AttackAt(v.carry.volume)
	v.pitchEnv.AttackAt(v.carry.pitch)
	v.panEnv.AttackAt(v.carry.pan)
	v.filterEnv.AttackAt(v.carry.filter)
	v.carry = envelopePositions{}
	v.initializeFilter()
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
		if stage, ok := v.voiceFilter.(*filter.ResonantFilter); ok && v.integerMixer {
			stage.UseIntegerMixer()
		}

		v.voiceFilter.SetPlaybackRate(outputRate)
	}

	return nil
}

func (v *itVoice[TPeriod]) ChangePortaInstrument(inst *instrument.Instrument[TPeriod, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]) bool {
	data, ok := inst.GetData().(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
	if !ok || v.inst == nil || v.inst.Static.ID == nil || inst.Static.ID == nil {
		return false
	}

	_, previous := v.inst.Static.ID.GetIndexAndSample()
	_, next := inst.Static.ID.GetIndexAndSample()
	if previous != next {
		return false
	}

	v.inst = inst
	v.filterEnvActive = data.PitchFiltMode
	v.fadeOnEnvelopeEnd = data.VolEnvFinishFadesOut
	v.volEnv.ReplaceEnvelope(data.VolEnv)
	v.panEnv.ReplaceEnvelope(data.PanEnv)
	v.pitchEnv.ReplaceEnvelope(data.PitchFiltEnv)
	v.filterEnv.ReplaceEnvelope(data.PitchFiltEnv)
	v.instrumentGain = 1
	if gain, set := data.MixingVolume.Get(); set {
		v.instrumentGain = gain.ToVolume()
	}

	v.applyFilterEnvelope(false)
	return true
}

func (v *itVoice[TPeriod]) Setup(inst *instrument.Instrument[TPeriod, itVolume.FineVolume, itVolume.Volume, itPanning.Panning]) error {
	v.inst = inst

	switch d := inst.GetData().(type) {
	case *instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning]:
		v.filterEnvActive = d.PitchFiltMode
		v.fadeOnEnvelopeEnd = d.VolEnvFinishFadesOut

		v.fadeout.Setup(component.FadeoutModulatorSettings{
			Enabled:   d.FadeOut.Mode != fadeout.ModeDisabled,
			GetActive: v.fadeoutActive,
			Amount:    d.FadeOut.Amount,
		})

		v.pitchPan.Setup(component.PitchPanModulatorSettings[itPanning.Panning]{
			PitchPanEnable:     d.PitchPan.Enabled,
			PitchPanCenter:     d.PitchPan.Center,
			PitchPanSeparation: d.PitchPan.Separation,
		})

		v.volEnv.Setup(d.VolEnv, 4)
		v.pitchEnv.Setup(d.PitchFiltEnv, 8)

		v.panEnv.SetupIT(component.EnvelopeSettings[itPanning.Panning, itPanning.Panning]{
			Envelope: d.PanEnv,
		})

		v.filterEnv.Setup(d.PitchFiltEnv, 8)

		v.instrumentGain = 1
		if gain, set := d.MixingVolume.Get(); set {
			v.instrumentGain = gain.ToVolume()
		}

		sample, _ := v.voicer.(*component.Sampler[TPeriod, itVolume.FineVolume, itVolume.Volume])
		wrapped := v.integerMixer && sample != nil && sample.WrappedLoopStart()
		if sample == nil {
			sample = new(component.Sampler[TPeriod, itVolume.FineVolume, itVolume.Volume])
		} else {
			*sample = component.Sampler[TPeriod, itVolume.FineVolume, itVolume.Volume]{}
		}

		_, fixed := v.pan.FixedPan()
		sample.Setup(component.SamplerSettings[TPeriod, itVolume.FineVolume, itVolume.Volume]{
			DownmixToMono:       fixed,
			IntegerLinear:       v.integerMixer,
			Sample:              d.Sample,
			CubicInterpolation:  v.cubicInterpolation,
			Resampler:           v.resampler,
			Paula:               v.paula,
			InstrumentResampler: inst.Static.Resampler,
			DefaultVolume:       inst.GetDefaultVolume(),
			MixVolume:           itVolume.MaxItFineVolume,
			WholeLoop:           d.Loop,
			SustainLoop:         d.SustainLoop,
		})
		sample.SetWrappedLoopStart(wrapped)
		v.voicer = sample

	default:
		v.voicer = nil
		return fmt.Errorf("unhandled instrument type: %T", d)
	}

	if inst == nil {
		return errors.New("instrument is nil")
	}

	mode := autovibrato.ImpulseTracker
	if legacy, ok := any(inst.Static.PC).(itPeriod.LegacyLinearConverter); ok && legacy.ModPlug {
		mode = autovibrato.ModPlug
	}

	v.autoVibrato.Setup(autovibrato.AutoVibratoSettings[TPeriod]{
		AutoVibratoConfig: inst.Static.AutoVibrato,
		Mode:              mode,
		SampleRate:        inst.SampleRate,
		Factory:           v.vibratoFactory,
	})

	info := inst.GetVoiceFilterInfo()
	current, resonant := v.voiceFilter.(*filter.ResonantFilter)
	params, valid := info.Params.(filter.ITResonantFilterParams)
	if resonant && info.Name == "itresonant" && valid {
		current.ApplyControls(params)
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

func (v *itVoice[TPeriod]) SetMicroTuning(target, depth, ticks int) {
	v.microTuning += (target - v.microTuning) / max(ticks, 1)
	v.tuningRatio = math.Exp2(float64(v.microTuning*depth) / (12 * 32768))
}

func (v *itVoice[TPeriod]) Reset() error {
	v.KeyModulator.Release()
	v.microTuning, v.tuningRatio = 0, 0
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
	if v.cutRamp {
		if v.gain.cutPending == 0 {
			v.Stop()
		}

		return nil
	}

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
	return v.cloneInto(nil, background)
}

func (v *itVoice[TPeriod]) CloneBackground(previous voice.Voice) voice.Voice {
	dst, _ := previous.(*itVoice[TPeriod])
	return v.cloneInto(dst, true)
}

func (v *itVoice[TPeriod]) cloneInto(dst *itVoice[TPeriod], background bool) *itVoice[TPeriod] {
	if dst == nil || dst == v || !dst.background || !dst.stopped {
		dst = new(itVoice[TPeriod])
		dst.bindCallbacks()
	}

	previousSampler, _ := dst.voicer.(*component.Sampler[TPeriod, itVolume.FineVolume, itVolume.Volume])
	previousFilter, _ := dst.voiceFilter.(*filter.ResonantFilter)
	*dst = itVoice[TPeriod]{
		KeyModulator:            dst.KeyModulator,
		fadeoutActive:           dst.fadeoutActive,
		cubicInterpolation:      v.cubicInterpolation,
		integerMixer:            v.integerMixer,
		originalMix:             v.originalMix,
		vibrato:                 v.vibrato,
		resampler:               v.resampler,
		paula:                   v.paula,
		inst:                    v.inst,
		background:              background,
		pitchAndFilterEnvShared: v.pitchAndFilterEnvShared,
		filterEnvActive:         v.filterEnvActive,
		instrumentGain:          v.instrumentGain,
		volumeSwing:             v.volumeSwing,
		panSwing:                v.panSwing,
		panEnabled:              v.panEnabled,
		random:                  v.random,
		initialRandom:           v.initialRandom,
		vibratoRandom:           v.vibratoRandom,
		vibratoFactory:          dst.vibratoFactory,
		fadeOnEnvelopeEnd:       v.fadeOnEnvelopeEnd,
		stopped:                 v.stopped,
		amp:                     v.amp.Clone(),
		gain:                    v.gain,
		finalVol:                v.finalVol,
		finalPan:                v.finalPan,
		surround:                v.surround,
		finalPeriod:             v.finalPeriod,
		pitchRatio:              v.pitchRatio,
		microTuning:             v.microTuning,
		tuningRatio:             v.tuningRatio,
		freq:                    v.freq.Clone(),
		autoVibrato:             v.autoVibrato.CloneWithFactory(dst.vibratoFactory),
		pan:                     v.pan.Clone(),
		pitchPan:                v.pitchPan.Clone(),
		pitchEnv:                v.pitchEnv.Clone(nil),
		shiftPitch:              v.shiftPitch,
		panEnv:                  v.panEnv.Clone(nil),
		filterEnv:               v.filterEnv.Clone(nil),
		vol0Opt:                 v.vol0Opt.Clone(),
	}

	dst.fadeout = v.fadeout.CloneFor(dst.fadeoutActive)
	dst.volEnv = v.volEnv.Clone(nil)
	dst.KeyModulator.CopyStateFrom(&v.KeyModulator)

	if source, ok := v.voicer.(*component.Sampler[TPeriod, itVolume.FineVolume, itVolume.Volume]); ok {
		dst.voicer = source.CloneInto(previousSampler)
	} else if v.voicer != nil {
		dst.voicer = v.voicer.Clone()
	}

	if source, ok := v.voiceFilter.(*filter.ResonantFilter); ok && previousFilter != nil && previousFilter != source {
		*previousFilter = *source
		dst.voiceFilter = previousFilter
	} else if v.voiceFilter != nil {
		dst.voiceFilter = v.voiceFilter.Clone()
	}

	if background && dst.pan.GetPanDelta() != 0 {
		dst.pan.SetPanDelta(0)
		dst.updateFinalPan()
	}

	return dst
}

func (v *itVoice[TPeriod]) RefreshFinal() error {
	return v.updateFinal()
}

func (v *itVoice[TPeriod]) updateFinal() error {
	if v.cutRamp || v.IsDone() {
		v.finalVol = 0
		return nil
	}

	// volume
	vol := v.amp.GetFinalVolume()
	volEnv := volume.Volume(v.volEnv.AppliedValue(256)) / 256
	fadeVol := v.fadeout.GetFinalVolume()
	if v.integerMixer && v.fadeout.IsActive() {
		fadeVol = v.fadeout.NextVolume()
	}

	instrumentGain := v.instrumentGain + v.volumeSwing
	if v.volumeSwing != 0 && v.inst != nil && v.inst.Static.LegacySwing {
		vol = v.amp.GetVolumeWithOffset(v.volumeSwing)
		instrumentGain = v.instrumentGain
	}

	v.finalVol = vol * instrumentGain * volEnv * fadeVol

	// period
	p, err := v.freq.GetFinalPeriod()
	if err != nil {
		return err
	}

	shifted, envelopeRatio := v.applyPitchEnvelope(p)
	v.finalPeriod, v.pitchRatio, err = v.autoVibrato.AdjustITPitch(shifted)
	if err != nil {
		return err
	}

	v.pitchRatio *= envelopeRatio
	if v.tuningRatio != 0 {
		v.pitchRatio *= v.tuningRatio
	}

	// panning
	v.updateFinalPan()
	return nil
}

func (v *itVoice[TPeriod]) updateFinalPan() {
	if pan, fixed := v.pan.FixedPan(); fixed {
		v.finalPan = pan
		return
	}

	pan := v.pan.GetPan()
	legacy := v.inst != nil && v.inst.Static.LegacyPitchPan
	if !legacy {
		pan = v.pitchPan.GetSeparatedPan(pan)
	}

	pan = pan.AddDelta(v.panSwing)
	pan = component.RelativePan(pan, v.GetCurrentPanEnvelope())
	if legacy && v.pitchPan.IsPitchPanEnabled() {
		pan = pan.AddDelta(types.PanDelta(int(v.pitchPan.GetPanSeparation())))
	}

	v.finalPan = types.AddPanningDelta(pan, v.pan.GetPanDelta()).ToPosition()
}
