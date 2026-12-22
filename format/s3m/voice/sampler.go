package voice

import (
	"github.com/gotracker/playback/filter"
	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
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

func (v *s3mVoice) PrepareSampleSwap(pos sampling.Pos, step sampling.Increment, frames int) {
	swap := v.swap
	if swap == nil {
		return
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

func (v *s3mVoice) QueueMODSample(inst *modInstrument) {
	v.swap = nil
	if v.inst == nil || inst == v.inst || v.stopped {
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

	change.sampler.Setup(component.SamplerSettings[period.Amiga, s3mVolume.FineVolume, s3mVolume.Volume]{
		Sample:              next.Sample,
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
			v.voicer, v.inst = &change.sampler, inst
			v.vol0Opt.Reset()
		}

		return
	}

	v.swap = change
}

type voicerPos interface {
	GetPos() sampling.Pos
	SetPos(pos sampling.Pos)
}

type voicerSampler interface {
	GetSample(pos sampling.Pos) volume.Matrix
}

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
	if _, ok := v.voicer.(voicerPos); !ok {
		return 0, nil
	}

	return v.voicer.GetNumChannels(), v.voiceFilter
}

func (v *s3mVoice) CanRenderParallel() bool {
	source, ok := v.voicer.(mixing.BlockSource)
	return v.swap == nil && ok && source.BlockChannels() > 0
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
	if swap := v.swap; swap != nil && pos.Pos >= swap.boundary {
		pos = swap.position(pos)
		v.voicer, v.inst, v.swap = &swap.sampler, swap.inst, nil
	}

	if vp, ok := v.voicer.(voicerPos); ok {
		vp.SetPos(pos)
	}
	return nil
}

func (v *s3mVoice) GetSample(pos sampling.Pos) volume.Matrix {
	if _, fm := v.voicer.(*fmVoice); fm {
		return volume.Matrix{Channels: 1}
	}

	var dry volume.Matrix
	if swap := v.swap; swap != nil && pos.Pos >= swap.boundary {
		dry = swap.sampler.GetSample(swap.position(pos))
	} else if sampler, ok := v.voicer.(voicerSampler); ok {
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
