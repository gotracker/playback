package voice

import (
	"errors"

	"github.com/gotracker/playback/filter"
	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	s3mPeriod "github.com/gotracker/playback/format/s3m/period"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/voice/component"
)

func (v *s3mVoice) MixST3(mix *mixing.ST3Mixer, global volume.Volume) error {
	source, ok := v.voicer.(sampling.SampleStream)
	if !ok || !v.IsActive() || v.opl2Channel.IsValid() {
		return nil
	}

	pitch, err := v.GetFinalPeriod()
	if err != nil || pitch.IsInvalid() {
		return err
	}

	pos, err := v.GetPos()
	if err != nil {
		return err
	}

	level := min(63, int(v.GetFinalVolume()*64)) * int(global*64) >> 6
	next := mix.Add(source, pos, pitch.ST3Frequency(), level, int(v.GetPan()), v.resampler.Mode() == sampling.Nearest)
	return v.SetPos(next)
}

func (v *s3mVoice) InstrumentNumber() int {
	if v.inst == nil {
		return 0
	}

	return v.inst.InstrumentNumber()
}

func (v *s3mVoice) SampleEnd() int {
	if v.swap != nil {
		return 0
	}

	return component.SampleEnd(v.voicer)
}

func (v *s3mVoice) InterpolationCost() int { return component.InterpolationCost(v.voicer) }

func (v *s3mVoice) CanCutRamp() bool {
	return v.Audible() && !v.IsMuted() && v.IsActive()
}

func (v *s3mVoice) BeginCutRamp() bool {
	if !v.CanCutRamp() {
		return false
	}

	v.StartCut()
	return true
}

func (v *s3mVoice) PrepareVolumeRamp(rate frequency.Frequency, frames int, preamp volume.Volume, profile panning.MixProfile) bool {
	_, fixed := v.FixedPan()
	if v.IsMuted() || !v.IsActive() || !fixed && v.GetPan() == s3mPanning.Surround {
		profile = panning.Default
	}

	pan := v.GetFinalPan()
	if _, mod := v.pc.(s3mPeriod.MODConverter); mod {
		v.FastVolumeRamp()
		if !fixed {
			switch v.GetPan() {
			case s3mPanning.DefaultPanningLeft:
				pan = s3mPanning.FromMOD(64).ToPosition()
			case s3mPanning.DefaultPanningRight:
				pan = s3mPanning.FromMOD(192).ToPosition()
			}
		}
	}

	return v.PrepareRamp(rate, frames, v.GetFinalVolume(), preamp, pan, profile)
}

func (v *s3mVoice) sampleGain() volume.Volume {
	if v.StereoGainRamp() != nil {
		return 1
	}

	return v.GetFinalVolume()
}

func (v *s3mVoice) VirtualSample() (int, filter.Filter) {
	return component.VirtualSample(v.voicer, v.voiceFilter)
}

func (v *s3mVoice) CanRenderParallel() bool {
	return !v.Cutting() && v.swap == nil && component.CanRenderParallel(v.voicer)
}

func (v *s3mVoice) CanSkipSamples() bool {
	return component.CanSkipSamples(v.voicer) && (v.swap == nil || v.swap.sampler.CanSkipSamples())
}

func (v *s3mVoice) Underruns() uint64 {
	misses := v.retiredMisses + component.Underruns(v.voicer)
	if v.swap != nil {
		misses += v.swap.sampler.Underruns()
	}

	return misses
}

func (v *s3mVoice) GetPos() (sampling.Pos, error) {
	pos, _ := component.SamplePosition(v.voicer)
	return pos, nil
}

func (v *s3mVoice) SetPos(pos sampling.Pos) error {
	if swap := v.swap; swap != nil && pos.Pos >= swap.boundary {
		outgoing := component.TakeSampleError(v.voicer)
		pos = swap.position(pos)
		v.commitMODSample(swap)
		incoming := component.SetSamplePosition(v.voicer, pos)
		if outgoing == nil {
			return incoming
		}

		if incoming != nil {
			return errors.Join(outgoing, incoming)
		}

		return outgoing
	}

	return component.SetSamplePosition(v.voicer, pos)
}

func (v *s3mVoice) GetSample(pos sampling.Pos) volume.Matrix {
	if v.PastCut() {
		return volume.Matrix{Channels: v.voicer.GetNumChannels()}
	}

	if _, fm := v.voicer.(*fmVoice); fm {
		return volume.Matrix{Channels: 1}
	}

	var dry volume.Matrix
	if swap := v.swap; swap != nil && pos.Pos >= swap.boundary {
		dry = swap.sampler.GetSample(swap.position(pos))
	} else if sampler, ok := v.voicer.(sampling.SampleStream); ok {
		dry = sampler.GetSample(pos)
		if dry.Channels == 0 {
			dry.Channels = v.voicer.GetNumChannels()
		}
	}

	vol := v.sampleGain()
	wet := dry.Apply(vol)
	if v.voiceFilter != nil {
		wet = v.voiceFilter.Filter(wet)
	}

	return wet
}

func (v *s3mVoice) SetSampleRate(rate frequency.Frequency) { v.sampleRate = rate }

func (v s3mVoice) GetSampleRate() frequency.Frequency {
	if v.sampleRate != 0 {
		return v.sampleRate
	}

	return v.inst.SampleRate
}

func (v *s3mVoice) PrepareMonoVoice() (mixing.MonoSource, mixing.MonoStage, bool) {
	source, ok := v.voicer.(mixing.MonoSource)
	if !ok || v.swap != nil || v.Cutting() {
		return nil, mixing.MonoStage{}, false
	}

	stage, ok := mixing.NewMonoStage(nil, v.sampleGain(), v.voiceFilter)
	return source, stage, ok
}

func (v *s3mVoice) PrepareBlockVoice() (mixing.BlockSource, mixing.BlockStage, bool) {
	source, ok := v.voicer.(mixing.BlockSource)
	if !ok || v.swap != nil || v.Cutting() {
		return nil, mixing.BlockStage{}, false
	}

	stage, ok := mixing.NewBlockStage(nil, v.sampleGain(), v.voiceFilter)
	return source, stage, ok
}
