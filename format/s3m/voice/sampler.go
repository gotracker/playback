package voice

import (
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
)

type voicerPos interface {
	GetPos() sampling.Pos
	SetPos(pos sampling.Pos)
}

type voicerSampler interface {
	GetSample(pos sampling.Pos) volume.Matrix
}

func (v *s3mVoice) InstrumentNumber() int { return v.inst.InstrumentNumber() }

func (v *s3mVoice) VirtualSample() (int, filter.Filter) {
	if _, ok := v.voicer.(voicerPos); !ok {
		return 0, nil
	}

	return v.voicer.GetNumChannels(), v.voiceFilter
}

func (v *s3mVoice) CanRenderParallel() bool {
	source, ok := v.voicer.(mixing.BlockSource)
	return ok && source.BlockChannels() > 0
}

func (v *s3mVoice) CanSkipSamples() bool {
	source, ok := v.voicer.(interface{ CanSkipSamples() bool })
	return ok && source.CanSkipSamples()
}

func (v *s3mVoice) Underruns() uint64 {
	if source, ok := v.voicer.(interface{ Underruns() uint64 }); ok {
		return source.Underruns()
	}

	return 0
}

func (v *s3mVoice) GetPos() (sampling.Pos, error) {
	if vp, ok := v.voicer.(voicerPos); ok {
		return vp.GetPos(), nil
	}
	return sampling.Pos{}, nil
}

func (v *s3mVoice) SetPos(pos sampling.Pos) error {
	if vp, ok := v.voicer.(voicerPos); ok {
		vp.SetPos(pos)
	}
	return nil
}

func (v *s3mVoice) GetSample(pos sampling.Pos) volume.Matrix {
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

func (v s3mVoice) GetSampleRate() frequency.Frequency {
	return v.inst.SampleRate
}

func (v *s3mVoice) PrepareMonoVoice() (mixing.MonoSource, mixing.MonoStage, bool) {
	source, ok := v.voicer.(mixing.MonoSource)
	if !ok {
		return nil, mixing.MonoStage{}, false
	}

	stage, ok := mixing.NewMonoStage(nil, v.GetFinalVolume(), v.voiceFilter)
	return source, stage, ok
}

func (v *s3mVoice) PrepareBlockVoice() (mixing.BlockSource, mixing.BlockStage, bool) {
	source, ok := v.voicer.(mixing.BlockSource)
	if !ok {
		return nil, mixing.BlockStage{}, false
	}

	stage, ok := mixing.NewBlockStage(nil, v.GetFinalVolume(), v.voiceFilter)
	return source, stage, ok
}
