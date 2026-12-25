package mixing

import (
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/volume"
)

const rampUnit = 1 << 12

func RampSamples(rate int, rising bool) int {
	micros := 952
	if rising {
		micros = 363
	}

	return max(1, (rate*micros+500000)/1000000)
}

type StereoRamp struct {
	OriginalMix       bool
	IntegerMixer      bool
	VolumeRampUp      uint16
	DisableFT2Ramping bool
	start, step       [2]int
	target            StereoFrame
	destination       StereoFrame
	last              StereoFrame
	gain, gainTarget  volume.Volume
	length            int
	pending           int
}

func (r *StereoRamp) Length() int { return r.length }

func (r *StereoRamp) Target() StereoFrame { return r.target }

func (r *StereoRamp) LastFrame() StereoFrame { return r.last }

func (r *StereoRamp) FinishAt(frames int) StereoRamp {
	r.target = r.at(frames - 1)
	r.length = min(r.length, frames)
	r.pending = 0
	return StereoRamp{target: r.target, IntegerMixer: r.IntegerMixer}
}

func VoiceRamp(source any) *StereoRamp {
	if voice, ok := source.(interface{ StereoGainRamp() *StereoRamp }); ok {
		return voice.StereoGainRamp()
	}

	return nil
}

func (r *StereoRamp) ApplyStem(data *Data, unity panning.PanMixer) {
	data.PanMatrix = unity
	data.residuals = data.residuals[:0]
	for frame := range data.Data {
		gain := r.at(frame)
		sample := &data.Data[frame]
		sample.Channels = 2
		for lane, level := range gain {
			input := sample.StaticMatrix[lane]
			value := input.ApplySingle(level)
			if r.IntegerMixer && (value >= 0.125 || value <= -0.125) {
				units := integerProduct(input, level)
				if int64(value*MixScale) != units {
					data.residuals = append(data.residuals, stemResidual{frame, lane, units})
				}
			}

			sample.StaticMatrix[lane] = value
		}
	}

	if size := len(data.Data); size != 0 {
		last := data.Data[size-1].StaticMatrix
		r.last = StereoFrame{last[0], last[1]}
	}
}

func (r *StereoRamp) levels(gain, preamp volume.Volume, pan panning.Position, profile panning.MixProfile) StereoFrame {
	levels := stereoLevels(pan, profile)
	voice := int(gain * 16384)
	attenuation := 2
	if r.OriginalMix {
		attenuation = 16
	}

	combined := int(volume.Volume(voice) * preamp * volume.Volume(attenuation) / 4)
	var target StereoFrame
	for lane, level := range levels {
		target[lane] = volume.Volume(int(volume.Volume(combined)*level)/attenuation) / rampUnit
	}

	return target
}

func (r *StereoRamp) ScalarGain() (volume.Volume, volume.Volume, int) {
	return r.gain, r.gainTarget, r.pending
}

func (r *StereoRamp) ResumeScalar(current, destination volume.Volume, remaining int, preamp volume.Volume, pan panning.Position, profile panning.MixProfile) {
	r.gain, r.gainTarget = current, destination
	r.target = r.levels(current, preamp, pan, profile)
	r.pending, r.length = remaining, remaining
	if remaining > 0 {
		r.destination = r.levels(destination, preamp, pan, profile)
		r.setSteps(r.target, r.destination, remaining)
	}
}

func (r *StereoRamp) Prepare(rate, frames int, fast bool, gain, preamp volume.Volume, pan panning.Position, profile panning.MixProfile) {
	target := r.levels(gain, preamp, pan, profile)
	r.gainTarget = gain
	if r.pending > 0 && target == r.destination {
		for lane := range r.start {
			r.start[lane] += (r.length - r.pending) * r.step[lane]
		}

		r.length = r.pending
		r.pending = max(0, r.length-frames)
		r.advanceGain(frames)
		r.target = target
		if r.pending > 0 {
			r.target = r.at(frames - 1)
		}

		return
	}

	previous := r.target
	r.target, r.destination, r.length, r.pending = target, target, 0, 0
	if target == previous {
		r.gain = gain
		return
	}

	rising := target[0] > previous[0] || target[1] > previous[1]
	length := RampSamples(rate, rising)
	if profile == panning.CompatibleFT2 && !r.DisableFT2Ramping {
		length = max(1, (rate+100)/200)
	}

	if rising && r.VolumeRampUp != 0 {
		length = InstrumentRampSamples(rate, r.VolumeRampUp)
	} else if !fast && previous != (StereoFrame{}) && target != (StereoFrame{}) {
		length = min(max(frames, length), 2048)
	}

	r.length = length
	r.setSteps(previous, target, length)
	r.advanceGain(frames)
	if frames < length {
		r.pending = length - frames
		r.target = r.at(frames - 1)
	}
}

func (r *StereoRamp) advanceGain(frames int) {
	if frames >= r.length {
		r.gain = r.gainTarget
	} else {
		r.gain += (r.gainTarget - r.gain) * volume.Volume(frames) / volume.Volume(r.length)
	}
}

func (r *StereoRamp) setSteps(previous, target StereoFrame, length int) {
	for lane := range target {
		end := int(target[lane] * rampUnit)
		delta := end - int(previous[lane]*rampUnit)
		r.step[lane] = delta * rampUnit / length
		r.start[lane] = (end - r.step[lane]*length/rampUnit) * rampUnit
	}
}

func InstrumentRampSamples(rate int, attack uint16) int {
	const unitsPerSecond = 100000
	return max(1, int(int64(rate)*int64(attack)/unitsPerSecond))
}

func (r *StereoRamp) at(frame int) StereoFrame {
	if frame >= r.length {
		return r.target
	}

	return StereoFrame{
		volume.Volume((r.start[0]+(frame+1)*r.step[0])>>12) / rampUnit,
		volume.Volume((r.start[1]+(frame+1)*r.step[1])>>12) / rampUnit,
	}
}
