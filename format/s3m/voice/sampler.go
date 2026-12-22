package voice

import (
	"errors"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/voice/component"
)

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

func (v *s3mVoice) VirtualSample() (int, filter.Filter) {
	return component.VirtualSample(v.voicer, v.voiceFilter)
}

func (v *s3mVoice) CanRenderParallel() bool {
	return v.swap == nil && component.CanRenderParallel(v.voicer)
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

	vol := v.GetFinalVolume()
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
	if !ok || v.swap != nil {
		return nil, mixing.MonoStage{}, false
	}

	stage, ok := mixing.NewMonoStage(nil, v.GetFinalVolume(), v.voiceFilter)
	return source, stage, ok
}

func (v *s3mVoice) PrepareBlockVoice() (mixing.BlockSource, mixing.BlockStage, bool) {
	source, ok := v.voicer.(mixing.BlockSource)
	if !ok || v.swap != nil {
		return nil, mixing.BlockStage{}, false
	}

	stage, ok := mixing.NewBlockStage(nil, v.GetFinalVolume(), v.voiceFilter)
	return source, stage, ok
}
