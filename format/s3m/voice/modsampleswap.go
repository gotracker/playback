package voice

import (
	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/voice/component"
	"github.com/gotracker/playback/voice/loop"
)

type modInstrument = instrument.Instrument[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]
type modPCM = instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]

type modSampleSwap struct {
	inst     *modInstrument
	sampler  component.Sampler[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume]
	boundary int
	start    int
	crossing sampling.Pos
}

func (swap *modSampleSwap) clone() *modSampleSwap {
	if swap == nil {
		return nil
	}

	clone := *swap
	swap.sampler.CloneInto(&clone.sampler)
	return &clone
}

func (v *s3mVoice) PrepareSampleSwap(pos sampling.Pos, step sampling.Increment, frames int) {
	swap := v.swap
	if swap == nil {
		return
	}

	if pos.Pos >= 0 && pos.Pos < swap.boundary && step > 0 {
		if end, ok := pos.ForwardSpan(step, frames); ok {
			if end.Pos >= swap.boundary {
				crossing := pos.EndFrame(swap.boundary, step, frames)
				swap.crossing, _ = pos.ForwardSpan(step, crossing)
			}
			return
		}
	}

	for range frames {
		pos.Advance(step)
		if pos.Pos >= swap.boundary {
			swap.crossing = pos
			return
		}
	}
}

func (swap *modSampleSwap) position(pos sampling.Pos) sampling.Pos {
	pos.Pos += swap.start - swap.crossing.Pos
	pos.Advance(-sampling.Increment(swap.crossing.Phase()))
	return pos
}

func modLoop(sample *modPCM) *loop.Normal {
	active := sample.SustainLoop
	if active == nil || !active.Enabled() {
		active = sample.Loop
	}

	if legacy, ok := active.(*loop.Legacy); ok {
		return &loop.Normal{Settings: legacy.Settings}
	}

	normal, _ := active.(*loop.Normal)
	return normal
}

func (v *s3mVoice) commitMODSample(swap *modSampleSwap) {
	v.retiredMisses += component.Underruns(v.voicer)
	v.voicer, v.inst, v.swap = &swap.sampler, swap.inst, nil
}

func (v *s3mVoice) QueueMODSample(inst *modInstrument) {
	v.swap = nil
	if v.inst == nil || inst == nil || inst == v.inst || v.stopped {
		return
	}

	old, ok := v.inst.GetData().(*modPCM)
	next, valid := inst.GetData().(*modPCM)
	if !ok || !valid || old.Sample == nil || next.Sample == nil {
		return
	}

	pos, _ := v.GetPos()
	change := &modSampleSwap{inst: inst, boundary: old.Sample.Length()}
	if active := modLoop(old); active != nil && active.Length() > 0 {
		if legacy, ok := old.SustainLoop.(*loop.Legacy); ok {
			if physical, wrapped := legacy.CalcPos(pos.Pos, change.boundary); wrapped {
				change.boundary = pos.Pos + active.End - physical
			}
		} else {
			physical, _ := active.CalcPos(pos.Pos, change.boundary)
			change.boundary = pos.Pos + active.End - physical
		}
	}

	incoming := modLoop(next)
	if incoming != nil && incoming.Length() > 0 {
		change.start = incoming.Begin
	} else {
		change.start = next.Sample.Length()
	}

	_, fixed := v.FixedPan()
	change.sampler.Setup(component.SamplerSettings[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume]{
		Sample:              next.Sample,
		DownmixToMono:       fixed,
		DefaultVolume:       inst.GetDefaultVolume(),
		MixVolume:           s3mVolume.MaxFineVolume,
		WholeLoop:           next.Loop,
		SustainLoop:         next.SustainLoop,
		CubicInterpolation:  v.cubicInterpolation,
		Resampler:           v.resampler,
		InstrumentResampler: inst.Static.Resampler,
		Paula:               v.paula,
	})
	change.sampler.Attack()
	change.crossing.Pos = change.boundary
	if component.SampleEnded(v.voicer) {
		if incoming != nil {
			v.commitMODSample(change)
			v.vol0Opt.Reset()
		}

		return
	}

	v.swap = change
}
