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

func (v *itVoice[TPeriod]) InstrumentNumber() int { return v.inst.InstrumentNumber() }

func (v *itVoice[TPeriod]) SampleEnd() int { return component.SampleEnd(v.voicer) }

func (v *itVoice[TPeriod]) InterpolationCost() int { return component.InterpolationCost(v.voicer) }

func (v *itVoice[TPeriod]) PostInsertGain() volume.Volume {
	if v.gain.useStereo {
		return v.GetFinalVolume() * v.gain.preamp
	}

	return v.GetFinalVolume()
}

func (v *itVoice[TPeriod]) sampleGain() volume.Volume {
	if v.gain.useStereo {
		return 1
	}

	return v.GetFinalVolume()
}

func (v *itVoice[TPeriod]) VirtualSample() (int, filter.Filter) {
	if _, ok := v.voicer.(voicerPos); !ok {
		return 0, nil
	}

	return v.voicer.GetNumChannels(), v.voiceFilter
}

func (v *itVoice[TPeriod]) CanRenderParallel() bool {
	source, ok := v.voicer.(mixing.BlockSource)
	return ok && !v.gain.skipSilent && source.BlockChannels() > 0
}

func (v *itVoice[TPeriod]) CanSkipSamples() bool {
	source, ok := v.voicer.(interface{ CanSkipSamples() bool })
	return ok && source.CanSkipSamples()
}

func (v *itVoice[TPeriod]) Underruns() uint64 {
	if source, ok := v.voicer.(interface{ Underruns() uint64 }); ok {
		return source.Underruns()
	}

	return 0
}

func (v *itVoice[TPeriod]) GetPos() (sampling.Pos, error) {
	if vp, ok := v.voicer.(voicerPos); ok {
		pos := vp.GetPos()
		pos.NearestAtUnity = v.integerMixer && !v.vibrato && !v.autoVibrato.IsAutoVibratoEnabled()
		return pos, nil
	}

	return sampling.Pos{}, nil
}

func (v *itVoice[TPeriod]) SetPos(pos sampling.Pos) error {
	if vp, ok := v.voicer.(voicerPos); ok {
		vp.SetPos(pos)
	}

	return nil
}

func (v *itVoice[TPeriod]) GetSample(pos sampling.Pos) volume.Matrix {
	if v.gain.skipSilent {
		if v.gain.audibleLeft == 0 {
			return volume.Matrix{Channels: v.voicer.GetNumChannels()}
		}

		v.gain.audibleLeft--
	}

	var samp volume.Matrix
	if sampler, ok := v.voicer.(voicerSampler); ok {
		samp = sampler.GetSample(pos)
		if samp.Channels == 0 {
			samp.Channels = v.voicer.GetNumChannels()
		}
	}

	if v.voiceFilter != nil {
		samp = v.voiceFilter.Filter(samp)
	}

	if v.gain.length > 0 {
		return samp.Apply(v.gain.next(0))
	}

	return samp.Apply(v.sampleGain())
}

func (v itVoice[TPeriod]) GetSampleRate() frequency.Frequency {
	return v.inst.SampleRate
}

func (v *itVoice[TPeriod]) PrepareMonoVoice() (mixing.MonoSource, mixing.MonoStage, bool) {
	source, ok := v.voicer.(mixing.MonoSource)
	if !ok || v.gain.skipSilent {
		return nil, mixing.MonoStage{}, false
	}

	stage, ok := mixing.NewMonoStage(v.voiceFilter, v.sampleGain(), nil)
	if v.gain.length > 0 {
		stage.Gain, stage.After = 1, &v.gain
	}

	return source, stage, ok
}

func (v *itVoice[TPeriod]) PrepareBlockVoice() (mixing.BlockSource, mixing.BlockStage, bool) {
	source, ok := v.voicer.(mixing.BlockSource)
	if !ok || v.gain.skipSilent {
		return nil, mixing.BlockStage{}, false
	}

	stage, ok := mixing.NewBlockStage(v.voiceFilter, v.sampleGain(), nil)
	if v.gain.length > 0 {
		stage.Gain, stage.After = 1, &v.gain
	}

	return source, stage, ok
}
