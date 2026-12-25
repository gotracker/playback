package voice

import (
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/voice/component"
)

func (v *xmVoice[TPeriod]) InstrumentNumber() int { return v.inst.InstrumentNumber() }

func (v *xmVoice[TPeriod]) SampleEnd() int { return component.SampleEnd(v.voicer) }

func (v *xmVoice[TPeriod]) InterpolationCost() int { return component.InterpolationCost(v.voicer) }

func (v *xmVoice[TPeriod]) CanCutRamp() bool {
	return v.Audible() && !v.IsMuted() && v.IsActive()
}

func (v *xmVoice[TPeriod]) BeginCutRamp() bool {
	if !v.CanCutRamp() {
		return false
	}

	v.StartCut()
	return true
}

func (v *xmVoice[TPeriod]) PrepareInstrumentAttack(rate frequency.Frequency, frames int) {
	if v.inst != nil && v.inst.Static.VolumeRampUp != 0 && v.IsActive() && !v.IsMuted() {
		v.scalar.prepare(int(rate), frames, v.inst.Static.VolumeRampUp, v.GetFinalVolume())
	} else {
		v.scalar = scalarAttack{}
	}
}

func (v *xmVoice[TPeriod]) PrepareVolumeRamp(rate frequency.Frequency, frames int, preamp volume.Volume, profile panning.MixProfile) bool {
	if v.surround || v.IsMuted() || !v.IsActive() {
		profile = panning.Default
	}

	var duration uint16
	if v.inst != nil {
		duration = v.inst.Static.VolumeRampUp
	}

	gain := v.GetFinalVolume()
	if previous := v.StereoGainRamp(); previous != nil && !profile.Tracker() {
		current, destination, remaining := previous.ScalarGain()
		v.scalar = scalarAttack{target: current}
		if remaining > 0 && current < destination && duration != 0 {
			v.scalar = scalarAttack{start: current, target: destination, length: remaining}
		}
	} else if previous == nil && profile.Tracker() {
		current := v.scalar.at(v.scalar.elapsed)
		if current != 0 {
			v.ResumeScalar(current, v.scalar.target, v.scalar.length-v.scalar.elapsed, preamp, v.GetFinalPan(), profile)
		}
	}

	v.SetVolumeRampUp(duration)
	stereo := v.PrepareRamp(rate, frames, gain, preamp, v.GetFinalPan(), profile)
	switch {
	case frames <= 0 || preamp == 0 || v.IsMuted() || !v.IsActive():
		v.scalar = scalarAttack{}
	case stereo:
		v.scalar = scalarAttack{target: gain}
	default:
		v.scalar.prepare(int(rate), frames, duration, gain)
	}

	return stereo
}

func (v *xmVoice[TPeriod]) sampleGain() volume.Volume {
	if v.StereoGainRamp() != nil {
		return 1
	}

	return v.GetFinalVolume()
}

func (v *xmVoice[TPeriod]) VirtualSample() (int, filter.Filter) {
	return component.VirtualSample(v.voicer, v.voiceFilter)
}

func (v *xmVoice[TPeriod]) CanRenderParallel() bool {
	return !v.Cutting() && component.CanRenderParallel(v.voicer)
}

func (v *xmVoice[TPeriod]) CanSkipSamples() bool {
	return component.CanSkipSamples(v.voicer)
}

func (v *xmVoice[TPeriod]) Underruns() uint64 {
	return component.Underruns(v.voicer)
}

func (v *xmVoice[TPeriod]) GetPos() (sampling.Pos, error) {
	pos, _ := component.SamplePosition(v.voicer)
	if v.IntegerMix() {
		pos.UseXMPingPong()
	}

	return pos, nil
}

func (v *xmVoice[TPeriod]) SetPos(pos sampling.Pos) error {
	return component.SetSamplePosition(v.voicer, pos)
}

func (v *xmVoice[TPeriod]) AlignPortaLoop() {
	if sample, ok := v.voicer.(interface{ AlignPortaLoop() }); ok {
		sample.AlignPortaLoop()
	}
}

func (v *xmVoice[TPeriod]) GetSample(pos sampling.Pos) volume.Matrix {
	if v.PastCut() {
		return volume.Matrix{Channels: v.voicer.GetNumChannels()}
	}

	var dry volume.Matrix
	if sampler, ok := v.voicer.(sampling.SampleStream); ok {
		dry = sampler.GetSample(pos)
		if dry.Channels == 0 {
			dry.Channels = v.voicer.GetNumChannels()
		}
	}

	vol := v.sampleGain()
	if v.scalar.length > 0 {
		vol = v.scalar.next(0)
	}

	wet := dry.Apply(vol)
	if v.voiceFilter != nil {
		wet = v.voiceFilter.Filter(wet)
	}

	return wet
}

func (v *xmVoice[TPeriod]) SetSampleRate(rate frequency.Frequency) { v.sampleRate = rate }

func (v xmVoice[TPeriod]) GetSampleRate() frequency.Frequency {
	if v.sampleRate != 0 {
		return v.sampleRate
	}

	return v.inst.SampleRate
}

func (v *xmVoice[TPeriod]) PrepareMonoVoice() (mixing.MonoSource, mixing.MonoStage, bool) {
	source, ok := v.voicer.(mixing.MonoSource)
	if !ok || v.Cutting() {
		return nil, mixing.MonoStage{}, false
	}

	stage, ok := mixing.NewMonoStage(nil, v.sampleGain(), v.voiceFilter)
	if v.scalar.length > 0 {
		stage.Gain, stage.Before = 1, &v.scalar
	}

	return source, stage, ok
}

func (v *xmVoice[TPeriod]) PrepareBlockVoice() (mixing.BlockSource, mixing.BlockStage, bool) {
	source, ok := v.voicer.(mixing.BlockSource)
	if !ok || v.Cutting() {
		return nil, mixing.BlockStage{}, false
	}

	stage, ok := mixing.NewBlockStage(nil, v.sampleGain(), v.voiceFilter)
	if v.scalar.length > 0 {
		stage.Gain, stage.Before = 1, &v.scalar
	}

	return source, stage, ok
}
