package voice

import (
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/volume"
)

type gainRamp struct {
	start, target, step volume.Volume
	length              int
	position            [4]int
	attackTarget        volume.Volume
	attackLeft          int
	fast                bool
	stereo              mixing.StereoRamp
	useStereo           bool
	preamp              volume.Volume
	audibleLeft         int
	skipSilent          bool
	cutPending          int
}

func (v *itVoice[TPeriod]) CutFrame() int {
	if v.cutRamp {
		return v.gain.audibleLeft
	}

	return 0
}

func (v *itVoice[TPeriod]) SilentPastNote() bool {
	return v.integerMixer && (v.amp.GetVolume() == 0 || v.amp.GetMixingVolume() == 0 || v.instrumentGain == 0)
}

func (v *itVoice[TPeriod]) CanCutRamp() bool {
	return v.gain.target != 0 && !v.IsMuted() && v.IsActive()
}

func (v *itVoice[TPeriod]) BeginCutRamp() bool {
	if !v.CanCutRamp() {
		return false
	}

	v.cutRamp = true
	v.finalVol = 0
	return true
}

func (v *itVoice[TPeriod]) FastVolumeRamp() {
	v.gain.fast = true
}

func (v *itVoice[TPeriod]) StereoGainRamp() *mixing.StereoRamp {
	if v.gain.useStereo {
		return &v.gain.stereo
	}

	return nil
}

func (v *itVoice[TPeriod]) PrepareVolumeRamp(rate frequency.Frequency, frames int, preamp volume.Volume, profile panning.MixProfile) bool {
	previous := v.gain.target
	if frames <= 0 || preamp == 0 || v.IsMuted() || !v.IsActive() {
		v.gain = gainRamp{}
		return false
	}

	fast := v.gain.fast
	var attack uint16
	if v.inst != nil {
		attack = v.inst.Static.VolumeRampUp
	}

	if profile.Tracker() && !v.surround && v.voicer.GetNumChannels() <= 2 {
		v.gain.stereo.OriginalMix = v.originalMix
		v.gain.stereo.IntegerMixer = v.integerMixer
		v.gain.stereo.VolumeRampUp = attack
		v.gain.stereo.DisableFT2Ramping = true
		if !v.gain.useStereo && previous != 0 {
			v.gain.stereo.ResumeScalar(previous, v.gain.attackTarget, v.gain.attackLeft, preamp, v.finalPan, profile)
		}

		v.gain.stereo.Prepare(int(rate), frames, fast, v.finalVol, preamp, v.finalPan, profile)
		v.gain.useStereo, v.gain.preamp = true, preamp
		v.gain.fast, v.gain.length, v.gain.target = false, 0, v.finalVol
		v.gain.attackLeft = 0
		length := v.gain.stereo.Length()
		v.gain.skipSilent = false
		v.gain.audibleLeft = 0
		if v.cutRamp {
			v.gain.cutPending = max(0, length-frames)
			v.gain.skipSilent = v.gain.cutPending == 0
		} else if length > 0 && length < frames && v.gain.stereo.Target() == (mixing.StereoFrame{}) && v.voiceFilter != nil {
			v.gain.skipSilent = v.CanSkipSamples()
		}

		if v.gain.skipSilent {
			v.gain.audibleLeft = length
		}

		return true
	}

	if v.gain.useStereo {
		current, target, remaining := v.gain.stereo.ScalarGain()
		previous = current
		if remaining > 0 && target == v.finalVol && current < target && attack != 0 {
			v.gain = gainRamp{start: current, attackTarget: target, length: remaining, attackLeft: remaining}
			v.gain.step = (target - current) / volume.Volume(remaining)
		}
	}

	if v.gain.attackLeft > 0 && v.gain.attackTarget == v.finalVol {
		v.gain.fast = false
		v.gain.prepareAttack(frames)
		return false
	}

	pending := v.gain.cutPending
	v.gain = gainRamp{start: previous, target: v.finalVol}
	if previous == v.finalVol {
		return false
	}

	length := mixing.RampSamples(int(rate), v.finalVol > previous)
	if v.cutRamp {
		if pending > 0 {
			length = pending
		}

		v.gain.cutPending = max(0, length-frames)
	}

	if v.finalVol > previous && attack != 0 {
		length = mixing.InstrumentRampSamples(int(rate), attack)
	} else if previous != 0 && v.finalVol != 0 && !fast {
		length = min(max(frames, length), 2048)
	}

	v.gain.length = length
	v.gain.step = (v.finalVol - previous) / volume.Volume(length)
	if frames < length && v.finalVol > previous && attack != 0 {
		v.gain.attackTarget, v.gain.attackLeft = v.finalVol, length
		v.gain.prepareAttack(frames)
	} else if frames < length {
		v.gain.target = previous + volume.Volume(frames)*v.gain.step
	}

	return false
}

func (r *gainRamp) prepareAttack(frames int) {
	for lane := range r.position {
		r.position[lane] = r.length - r.attackLeft
	}

	r.attackLeft = max(0, r.attackLeft-frames)
	r.target = r.attackTarget
	if r.attackLeft > 0 {
		r.target = r.start + volume.Volume(r.length-r.attackLeft)*r.step
	}
}

func (r *gainRamp) next(lane int) volume.Volume {
	if r.position[lane]+1 < r.length {
		r.position[lane]++
		return r.start + volume.Volume(r.position[lane])*r.step
	}

	return r.target
}

func (r *gainRamp) ProcessMono(samples []volume.Volume) {
	r.ProcessChannel(0, samples)
}

func (r *gainRamp) ProcessChannel(lane int, samples []volume.Volume) {
	for index, sample := range samples {
		samples[index] = sample.ApplySingle(r.next(lane))
	}
}
