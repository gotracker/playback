package settings

import (
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/song"
)

type GainPolicy struct {
	GlobalOnVoices bool
	FMPreamp       int
	pcmPreamp      volume.Volume
}

func (policy GainPolicy) UseSongPreamp(mix *song.SampleMix) bool {
	return !policy.GlobalOnVoices && mix == nil
}

func (policy *GainPolicy) Master(data song.Data, mode FMMode, gain volume.Volume) volume.Volume {
	if source, ok := data.(interface{ OPL3Preamp() int }); ok && mode == FMOPL3 && gain > 0 {
		if level := source.OPL3Preamp(); level > 0 {
			policy.FMPreamp, policy.pcmPreamp = level, gain
			return 1
		}
	}

	return gain
}

func (policy GainPolicy) Split(global volume.Volume, mix *song.SampleMix) (volume.Volume, volume.Volume) {
	if policy.GlobalOnVoices {
		return global, 1
	}

	if mix != nil {
		if mix.GlobalVolumeOnSamples {
			return mix.PreAmp * global, 1
		}

		return mix.PreAmp, global
	}

	if policy.FMPreamp > 0 {
		return policy.pcmPreamp, global
	}

	return 1, global
}

func (policy GainPolicy) SynthGain(data song.Data) volume.Volume {
	if source, ok := data.(interface{ OPL2Gain() volume.Volume }); ok && !policy.GlobalOnVoices {
		return source.OPL2Gain()
	}

	return 1
}

func (policy GainPolicy) SynthVolume(level, sampleGain volume.Volume) volume.Volume {
	if policy.GlobalOnVoices {
		return sampleGain
	}

	return level
}
