package voice

import (
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/voice/component"
)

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
	return component.VirtualSample(v.voicer, v.voiceFilter)
}

func (v *itVoice[TPeriod]) CanRenderParallel() bool {
	return !v.gain.skipSilent && component.CanRenderParallel(v.voicer)
}

func (v *itVoice[TPeriod]) CanSkipSamples() bool {
	return component.CanSkipSamples(v.voicer)
}

func (v *itVoice[TPeriod]) Underruns() uint64 {
	return component.Underruns(v.voicer)
}

func (v *itVoice[TPeriod]) GetPos() (sampling.Pos, error) {
	pos, ok := component.SamplePosition(v.voicer)
	if ok {
		pos.NearestAtUnity = v.integerMixer && !v.vibrato && !v.autoVibrato.IsAutoVibratoEnabled()
	}

	return pos, nil
}

func (v *itVoice[TPeriod]) SetPos(pos sampling.Pos) error {
	return component.SetSamplePosition(v.voicer, pos)
}

func (v *itVoice[TPeriod]) AlignPortaLoop() {
	if sample, ok := v.voicer.(interface{ AlignPortaLoop() }); ok {
		sample.AlignPortaLoop()
	}
}

func (v *itVoice[TPeriod]) GetSample(pos sampling.Pos) volume.Matrix {
	if v.gain.skipSilent {
		if v.gain.audibleLeft == 0 {
			return volume.Matrix{Channels: v.voicer.GetNumChannels()}
		}

		v.gain.audibleLeft--
	}

	var samp volume.Matrix
	if sampler, ok := v.voicer.(sampling.SampleStream); ok {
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
