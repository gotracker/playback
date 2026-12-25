package component

import (
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/volume"
)

type SampleRamp struct {
	DisableFT2Ramping bool
	stereo            mixing.StereoRamp
	active            bool
	fast              bool
	cut               bool
	remaining         int
}

func NewSampleRamp(integer bool) SampleRamp {
	return SampleRamp{stereo: mixing.StereoRamp{IntegerMixer: integer}}
}

func (r *SampleRamp) IntegerMix() bool { return r.stereo.IntegerMixer }

func (r *SampleRamp) RestartSampleRamp() {
	*r = SampleRamp{DisableFT2Ramping: r.DisableFT2Ramping, stereo: mixing.StereoRamp{IntegerMixer: r.IntegerMix()}, fast: true}
}

func (r *SampleRamp) FastVolumeRamp() { r.fast = true }

func (r *SampleRamp) SetVolumeRampUp(attack uint16) { r.stereo.VolumeRampUp = attack }

func (r *SampleRamp) ResumeScalar(current, destination volume.Volume, remaining int, preamp volume.Volume, pan panning.Position, profile panning.MixProfile) {
	r.stereo.ResumeScalar(current, destination, remaining, preamp, pan, profile)
}

func (r *SampleRamp) Audible() bool {
	return r.active && r.stereo.Target() != (mixing.StereoFrame{})
}

func (r *SampleRamp) StartCut() { r.cut = true }

func (r *SampleRamp) Cutting() bool { return r.cut }

func (r *SampleRamp) CutFrame() int { return max(0, r.remaining) }

func (r *SampleRamp) CutCompletes() bool { return r.cut && r.remaining >= 0 }

func (r *SampleRamp) PastCut() bool {
	if !r.CutCompletes() {
		return false
	}

	if r.remaining == 0 {
		return true
	}

	r.remaining--
	return false
}

func (r *SampleRamp) PrepareRamp(rate frequency.Frequency, frames int, gain, preamp volume.Volume, pan panning.Position, profile panning.MixProfile) bool {
	r.active = frames > 0 && profile.Tracker()
	if r.active {
		r.stereo.DisableFT2Ramping = r.DisableFT2Ramping
		r.stereo.Prepare(int(rate), frames, r.fast, gain, preamp, pan, profile)
		if r.cut {
			r.remaining = r.stereo.Length()
			if r.remaining > frames {
				r.remaining = -1
			}
		}
	} else {
		r.remaining = 0
		r.stereo = mixing.StereoRamp{IntegerMixer: r.IntegerMix()}
	}

	r.fast = false
	return r.active
}

func (r *SampleRamp) StereoGainRamp() *mixing.StereoRamp {
	if r.active {
		return &r.stereo
	}

	return nil
}
