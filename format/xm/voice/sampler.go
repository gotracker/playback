package voice

import (
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/voice/component"
)

type voicerPos interface {
	GetPos() sampling.Pos
	SetPos(pos sampling.Pos)
}

type voicerSampler interface {
	GetSample(pos sampling.Pos) volume.Matrix
}

func (v *xmVoice[TPeriod]) InstrumentNumber() int { return v.inst.InstrumentNumber() }

func (v *xmVoice[TPeriod]) SampleEnd() int { return component.SampleEnd(v.voicer) }

func (v *xmVoice[TPeriod]) InterpolationCost() int { return component.InterpolationCost(v.voicer) }

func (v *xmVoice[TPeriod]) VirtualSample() (int, filter.Filter) {
	if _, ok := v.voicer.(voicerPos); !ok {
		return 0, nil
	}

	return v.voicer.GetNumChannels(), v.voiceFilter
}

func (v *xmVoice[TPeriod]) CanRenderParallel() bool {
	source, ok := v.voicer.(mixing.BlockSource)
	return ok && source.BlockChannels() > 0
}

func (v *xmVoice[TPeriod]) CanSkipSamples() bool {
	source, ok := v.voicer.(interface{ CanSkipSamples() bool })
	return ok && source.CanSkipSamples()
}

func (v *xmVoice[TPeriod]) Underruns() uint64 {
	if source, ok := v.voicer.(interface{ Underruns() uint64 }); ok {
		return source.Underruns()
	}

	return 0
}

func (v *xmVoice[TPeriod]) GetPos() (sampling.Pos, error) {
	if vp, ok := v.voicer.(voicerPos); ok {
		return vp.GetPos(), nil
	}
	return sampling.Pos{}, nil
}

func (v *xmVoice[TPeriod]) SetPos(pos sampling.Pos) error {
	if vp, ok := v.voicer.(voicerPos); ok {
		vp.SetPos(pos)
	}
	return nil
}

func (v *xmVoice[TPeriod]) GetSample(pos sampling.Pos) volume.Matrix {
	var dry volume.Matrix
	if sampler, ok := v.voicer.(voicerSampler); ok {
		dry = sampler.GetSample(pos)
		if dry.Channels == 0 {
			dry.Channels = v.voicer.GetNumChannels()
		}
	}

	vol := v.GetFinalVolume()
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
	if !ok {
		return nil, mixing.MonoStage{}, false
	}

	stage, ok := mixing.NewMonoStage(nil, v.GetFinalVolume(), v.voiceFilter)
	return source, stage, ok
}

func (v *xmVoice[TPeriod]) PrepareBlockVoice() (mixing.BlockSource, mixing.BlockStage, bool) {
	source, ok := v.voicer.(mixing.BlockSource)
	if !ok {
		return nil, mixing.BlockStage{}, false
	}

	stage, ok := mixing.NewBlockStage(nil, v.GetFinalVolume(), v.voiceFilter)
	return source, stage, ok
}
