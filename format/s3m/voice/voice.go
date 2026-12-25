package voice

import (
	"errors"
	"fmt"

	"github.com/gotracker/opl2"

	"github.com/gotracker/playback/filter"
	s3mFilter "github.com/gotracker/playback/format/s3m/filter"
	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/component"
)

type fmVoice = component.OPL2[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume]

type s3mVoice struct {
	inst          *instrument.Instrument[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]
	opl2Chip      *opl2.Chip
	opl2Slots     *component.OPL2Slots
	dualOPL2      *component.DualOPL2
	opl2Rhythm    *component.OPL2Rhythm
	opl3Slots     *component.OPL3Slots
	opl2Channel   index.OPLChannel
	pc            period.PeriodConverter[period.Amiga]
	sampleRate    frequency.Frequency
	swap          *modSampleSwap
	retiredMisses uint64

	component.KeyModulator

	stopped bool
	voicer  component.Voicer[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume]
	component.AmpModulator[s3mVolume.FineVolume, s3mVolume.Volume]
	component.FreqModulator[period.Amiga]
	component.PanModulator[s3mPanning.Panning]
	opl2               component.OPL2Registers
	opl2VolumeGated    bool
	channelGain        s3mVolume.Volume
	vol0Opt            component.Vol0Optimization
	voiceFilter        filter.Filter
	cubicInterpolation bool
	resampler          *sampling.Resampler
	paula              *sampling.PaulaSettings
	component.SampleRamp
}

var (
	_ voice.Sampler                                                                = (*s3mVoice)(nil)
	_ voice.AmpModulator[s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume] = (*s3mVoice)(nil)
	_ voice.FreqModulator[period.Amiga]                                            = (*s3mVoice)(nil)
	_ voice.PanModulator[s3mPanning.Panning]                                       = (*s3mVoice)(nil)
)

func New(config voice.VoiceConfig[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]) voice.RenderVoice[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning] {
	v := &s3mVoice{
		SampleRamp:         component.NewSampleRamp(config.IntegerMixer),
		channelGain:        64,
		cubicInterpolation: config.CubicInterpolation,
		resampler:          config.Resampler,
		paula:              config.Paula,
		pc:                 config.PC,
		opl2Chip:           config.OPLChip,
		opl2Channel:        config.OPLChannel,
	}

	v.bindCallbacks()

	v.AmpModulator.Setup(component.AmpModulatorSettings[s3mVolume.FineVolume, s3mVolume.Volume]{
		Active:              true,
		DefaultMixingVolume: config.InitialMixing,
		DefaultVolume:       config.InitialVolume,
	})

	v.FreqModulator.Setup(component.FreqModulatorSettings[period.Amiga]{
		PC: config.PC,
	})

	v.PanModulator.Setup(component.PanModulatorSettings[s3mPanning.Panning]{
		Enabled:    config.PanEnabled,
		InitialPan: config.InitialPan,
		FixedPan:   config.FixedPan,
	})

	v.vol0Opt.Setup(config.Vol0Optimization)

	return v
}

func (v *s3mVoice) bindCallbacks() {
	v.KeyModulator.Setup(component.KeyModulatorSettings{
		Attack:          v.doAttack,
		Release:         v.doRelease,
		Fadeout:         v.doFadeout,
		DeferredAttack:  v.doDeferredAttack,
		DeferredRelease: v.doDeferredRelease,
	})
}

func (v *s3mVoice) SetOPL2Chip(chip *opl2.Chip) {
	v.BindOPL2(chip, nil)
}

func (v *s3mVoice) BindDualOPL2(pair *component.DualOPL2) {
	v.dualOPL2, v.opl2Rhythm, v.opl3Slots = pair, nil, nil
	if current, ok := v.voicer.(*fmVoice); ok {
		current.BindDualOPL2(pair)
	}
}

func (v *s3mVoice) BindOPL2Rhythm(rhythm *component.OPL2Rhythm) {
	v.opl2Rhythm, v.opl3Slots, v.dualOPL2 = rhythm, nil, nil
	if current, ok := v.voicer.(*fmVoice); ok {
		current.BindRhythm(rhythm)
	}
}

func (v *s3mVoice) BindOPL3(slots *component.OPL3Slots) {
	v.opl3Slots, v.opl2Rhythm, v.dualOPL2 = slots, nil, nil
	if current, ok := v.voicer.(*fmVoice); ok {
		current.BindOPL3(slots)
	}
}

func (v *s3mVoice) BindOPL2(chip *opl2.Chip, slots *component.OPL2Slots) {
	v.opl3Slots, v.opl2Rhythm, v.dualOPL2 = nil, nil, nil
	v.opl2Chip = chip
	v.opl2Slots = slots
	if fm, ok := v.voicer.(*fmVoice); ok {
		fm.Bind(chip, slots)
	}
}

func (v *s3mVoice) ApplyChannelGain(amount int, absolute bool) {
	if !absolute {
		amount += int(v.channelGain)
	}

	v.channelGain = s3mVolume.Volume(min(max(amount, 0), 64))
}

func (v *s3mVoice) GetFinalVolume() volume.Volume {
	if v.Cutting() {
		return 0
	}

	return v.AmpModulator.GetFinalVolume() * v.channelGain.ToVolume()
}

func (v *s3mVoice) doAttack() {
	v.RestartSampleRamp()
	v.vol0Opt.Reset()

	if v.voicer != nil {
		v.voicer.Attack()
	}
}

func (v *s3mVoice) doRelease() {
	if v.voicer != nil {
		v.voicer.Release()
	}
}

func (v *s3mVoice) doFadeout() {
}

func (v *s3mVoice) doDeferredAttack() {
	if _, ok := v.voicer.(*fmVoice); ok && (v.IsMuted() || v.stopped) {
		return
	}

	if v.voicer != nil {
		v.voicer.DeferredAttack()
	}
}

func (v *s3mVoice) doDeferredRelease() {
	if v.voicer != nil {
		v.voicer.DeferredRelease()
	}
}

func (v *s3mVoice) SetPlaybackRate(outputRate frequency.Frequency) error {
	if v.voiceFilter != nil {
		v.voiceFilter.SetPlaybackRate(outputRate)
	}
	return nil
}

func (v *s3mVoice) SetPeriod(p period.Amiga) error {
	if p.IsInvalid() {
		v.Stop()
		return nil
	}
	return v.FreqModulator.SetPeriod(p)
}

func (v *s3mVoice) fmRegisters(patch *instrument.OPL2) component.OPL2Registers {
	operator := func(data instrument.OPL2OperatorData) component.OPL2Operator {
		return component.OPL2Operator{
			Reg20: data.GetReg20(),
			Reg40: data.GetReg40(),
			Reg60: data.GetReg60(),
			Reg80: data.GetReg80(),
			RegE0: data.GetRegE0(),
		}
	}

	registers := component.OPL2Registers{
		Mod: operator(patch.Modulator), Car: operator(patch.Carrier), RegC0: patch.GetRegC0(),
		RhythmBit: patch.RhythmBit, ZeroHzStop: patch.ZeroHzStop,
	}
	if patch.ChannelDetune && v.opl2Channel.IsValid() {
		registers.FNumberOffset = uint8(v.opl2Channel) & 3
	}

	return registers
}

func (v *s3mVoice) SwapOPLInstrument(inst *instrument.Instrument[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]) bool {
	fm, active := v.voicer.(*fmVoice)
	patch, melodic := inst.Inst.(*instrument.OPL2)
	if !active || !melodic || v.stopped || v.IsMuted() || patch.RhythmBit != v.opl2.RhythmBit {
		return false
	}

	v.inst, v.opl2 = inst, v.fmRegisters(patch)
	fm.SetPatch(v.opl2, inst.SampleRate, inst.GetDefaultVolume())
	return true
}

func (v *s3mVoice) Setup(inst *instrument.Instrument[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]) error {
	if fm, ok := v.voicer.(*fmVoice); ok {
		fm.Cut()
	}

	v.inst = inst
	v.retiredMisses = 0

	switch d := inst.GetData().(type) {
	case *instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]:
		v.KeyModulator.SetAttackTriggersRelease(false)
		if err := v.AmpModulator.SetMixingVolumeOverride(d.MixingVolume); err != nil {
			return err
		}

		var s component.Sampler[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume]
		_, fixed := v.FixedPan()
		s.Setup(component.SamplerSettings[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume]{
			Sample:              d.Sample,
			DownmixToMono:       fixed,
			IntegerLinear:       v.IntegerMix(),
			CubicInterpolation:  v.cubicInterpolation,
			Resampler:           v.resampler,
			InstrumentResampler: inst.Static.Resampler,
			Paula:               v.paula,
			DefaultVolume:       inst.GetDefaultVolume(),
			MixVolume:           s3mVolume.MaxFineVolume,
			WholeLoop:           d.Loop,
			SustainLoop:         d.SustainLoop,
		})
		v.voicer = &s

	case *instrument.OPL2:
		override := v.AmpModulator.GetMixingVolumeOverride()
		override.Reset()
		if err := v.AmpModulator.SetMixingVolumeOverride(override); err != nil {
			return err
		}

		if err := v.KeyModulator.SetAttackTriggersRelease(true); err != nil {
			return err
		}

		v.opl2 = v.fmRegisters(d)

		if current, ok := v.voicer.(*fmVoice); ok && (v.opl3Slots != nil || v.dualOPL2 != nil) {
			current.SetPatch(v.opl2, inst.SampleRate, inst.GetDefaultVolume())
			break
		}

		var o fmVoice
		o.Setup(v.opl2Chip, int(v.opl2Channel), v.opl2, v.pc, inst.SampleRate, inst.GetDefaultVolume())
		if v.opl2Rhythm != nil {
			o.BindRhythm(v.opl2Rhythm)
		} else if v.dualOPL2 != nil {
			o.BindDualOPL2(v.dualOPL2)
		} else if v.opl3Slots != nil {
			o.BindOPL3(v.opl3Slots)
		} else {
			o.Bind(v.opl2Chip, v.opl2Slots)
		}

		v.voicer = &o

	default:
		return fmt.Errorf("unhandled instrument type: %T", d)
	}

	if inst == nil {
		return errors.New("instrument is nil")
	}

	info := inst.GetVoiceFilterInfo()
	f, err := s3mFilter.Factory(info.Name, inst.SampleRate, info.Params)
	if err != nil {
		return fmt.Errorf("filter factory(%q) error: %w", info.Name, err)
	}

	if _, macro := v.voiceFilter.(*filter.ResonantFilter); !macro || f != nil {
		v.voiceFilter = f
	}

	return v.Reset()
}

func (v *s3mVoice) PrepareFilterAttack(local bool) {
	if stage, ok := v.voiceFilter.(*filter.ResonantFilter); ok {
		stage.ResetHistory()
		if local {
			stage.Suspend()
		}
	}
}

func (v *s3mVoice) SetITFilterMode(highpass, extended bool) {
	if stage, ok := v.voiceFilter.(*filter.ResonantFilter); ok {
		stage.SetHighpass(highpass)
	} else {
		v.voiceFilter = filter.NewITResonantFilter(0, 0, extended, highpass)
	}
}

func (v *s3mVoice) SetITFilter(cutoff, resonance uint8, extended, trigger bool) {
	if stage, ok := v.voiceFilter.(*filter.ResonantFilter); ok {
		stage.ApplyControls(filter.ITResonantFilterParams{Cutoff: cutoff, Resonance: resonance, ExtendedFilterRange: extended})
	} else {
		v.voiceFilter = filter.NewITResonantFilter(cutoff, resonance, extended, false)
	}

	if stage, ok := v.voiceFilter.(*filter.ResonantFilter); ok {
		stage.SetEnvelopeModifier(256, trigger)
	}
}

func (v *s3mVoice) Reset() error {
	v.sampleRate = 0
	v.swap = nil
	// Undo Stop's cut without overriding the tremor effect on other resets.
	if v.stopped {
		if err := v.AmpModulator.SetActive(true); err != nil {
			return err
		}

		v.stopped = false
	}

	return errors.Join(
		v.AmpModulator.Reset(),
		v.FreqModulator.Reset(),
		v.PanModulator.Reset(),
		v.vol0Opt.Reset(),
	)
}

func (v *s3mVoice) Stop() {
	if fm, ok := v.voicer.(*fmVoice); ok {
		fm.Cut()
	}

	v.stopped = true
	_ = v.AmpModulator.SetActive(false)
}

func (v *s3mVoice) SetMuted(muted bool) error {
	if err := v.AmpModulator.SetMuted(muted); err != nil {
		return err
	}

	if fm, ok := v.voicer.(*fmVoice); ok && muted {
		v.KeyModulator.DeferredUpdate()
		fm.Cut()
	}

	return nil
}

func (v s3mVoice) IsMuted() bool {
	return v.AmpModulator.IsMuted()
}

func (v s3mVoice) CanRestartSample() bool {
	return !v.stopped && component.SampleEnded(v.voicer) && !v.vol0Opt.IsDone()
}

func (v s3mVoice) IsDone() bool {
	if v.voicer == nil || v.stopped || component.SampleEnded(v.voicer) {
		return true
	}

	return v.vol0Opt.IsDone()
}

func (v *s3mVoice) SetOPL2VolumeGated(gated bool) {
	v.opl2VolumeGated = gated
}

func (v *s3mVoice) GetFinalPeriod() (period.Amiga, error) {
	pitch, err := v.FreqModulator.GetFinalPeriod()
	if _, tuned := v.pc.(period.TunedAmigaConverter); tuned && !pitch.IsInvalid() {
		pitch = max(64, pitch)
	}

	return pitch, err
}

func (v *s3mVoice) GetFinalPan() panning.Position {
	if pan, fixed := v.FixedPan(); fixed {
		return pan
	}

	if delta := v.GetPanDelta(); delta != 0 || v.IntegerMix() {
		return v.GetPan().Fine().AddDelta(delta).ToPosition()
	}

	return v.PanModulator.GetFinalPan()
}

func (v *s3mVoice) Tick() error {
	if v.Cutting() {
		if v.CutCompletes() {
			v.Stop()
		}

		return nil
	}

	// has to be after the mod/env updates
	v.KeyModulator.DeferredUpdate()

	if o, ok := v.voicer.(*fmVoice); ok && !v.IsMuted() && !v.stopped {
		fp, err := v.GetFinalPeriod()
		if err != nil {
			return err
		}

		gain := v.GetFinalVolume()
		if v.opl2VolumeGated {
			gain = 0
		}

		if v.opl3Slots != nil || v.dualOPL2 != nil {
			pan := v.GetPan()
			if delta := v.GetPanDelta(); delta != 0 {
				pan = pan.Fine().AddDelta(delta)
			}

			position, fixed := v.FixedPan()
			switch {
			case fixed:
				o.SetOPLPan(int(panning.FromStereoPosition(position, 0, 256) + 0.5))
			case pan == s3mPanning.Surround:
				o.SetOPLPan(128)
			case pan >= 256:
				o.SetOPLPan(int(pan) - 256)
			default:
				o.SetOPLPan(int(pan) * 256 / 15)
			}
		}

		o.Advance(gain, fp)
	}

	v.KeyModulator.Advance()
	return nil
}

func (v *s3mVoice) RowEnd() error {
	v.vol0Opt.ObserveVolume(v.GetFinalVolume())
	return nil
}

func (v *s3mVoice) Clone(bool) voice.Voice {
	return v.CloneBackground(nil)
}

func (v *s3mVoice) CloneBackground(previous voice.Voice) voice.Voice {
	vv, _ := previous.(*s3mVoice)
	if vv == nil || vv == v || !vv.stopped {
		vv = new(s3mVoice)
		vv.bindCallbacks()
	}

	reader, _ := vv.voicer.(*component.Sampler[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume])
	*vv = s3mVoice{
		KeyModulator:       vv.KeyModulator,
		SampleRamp:         v.SampleRamp,
		pc:                 v.pc,
		swap:               v.swap.clone(),
		sampleRate:         v.sampleRate,
		cubicInterpolation: v.cubicInterpolation,
		resampler:          v.resampler,
		paula:              v.paula,
		inst:               v.inst,
		opl2Chip:           v.opl2Chip,
		opl2Slots:          v.opl2Slots,
		dualOPL2:           v.dualOPL2,
		opl2Rhythm:         v.opl2Rhythm,
		opl3Slots:          v.opl3Slots,
		opl2Channel:        v.opl2Channel,
		stopped:            v.stopped,
		AmpModulator:       v.AmpModulator.Clone(),
		FreqModulator:      v.FreqModulator.Clone(),
		PanModulator:       v.PanModulator.Clone(),
		opl2:               v.opl2.Clone(),
		opl2VolumeGated:    v.opl2VolumeGated,
		channelGain:        v.channelGain,
		vol0Opt:            v.vol0Opt.Clone(),
	}

	vv.KeyModulator.CopyStateFrom(&v.KeyModulator)
	if source, ok := v.voicer.(*component.Sampler[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume]); ok {
		vv.voicer = source.CloneInto(reader)
	} else if v.voicer != nil {
		vv.voicer = v.voicer.Clone()
	}

	if v.voiceFilter != nil {
		vv.voiceFilter = v.voiceFilter.Clone()
	}

	return vv
}
