package voice

import (
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/voice/mixer"
)

func RenderAndTick[TPeriod Period](in Voice, pc period.PeriodConverter[TPeriod], centerAheadPan panning.PanMixer, details mixer.Details, out mixer.ApplyFilter) (*mixing.Data, error) {
	return renderAndTick(in, pc, centerAheadPan, details, out, nil, 0)
}

// RenderStereoAndTick shares the premix path's voice lifetime and position updates.
func RenderStereoAndTick[TPeriod Period](in Voice, pc period.PeriodConverter[TPeriod],
	details mixer.Details, out mixer.ApplyFilter, bus *mixing.StereoMixer, slot int) error {
	_, err := renderAndTick(in, pc, nil, details, out, bus, slot)
	return err
}

func renderAndTick[TPeriod Period](in Voice, pc period.PeriodConverter[TPeriod],
	centerAheadPan panning.PanMixer, details mixer.Details, out mixer.ApplyFilter,
	bus *mixing.StereoMixer, slot int) (*mixing.Data, error) {
	if in.IsDone() {
		return nil, nil
	}

	defer in.Tick()

	rs, ok := in.(RenderSampler[TPeriod])
	if !ok {
		return nil, nil
	}

	if !rs.IsActive() {
		return nil, nil
	}

	pos, err := rs.GetPos()
	if err != nil {
		return nil, err
	}

	p, err := rs.GetFinalPeriod()
	if err != nil {
		return nil, err
	}

	if err := in.SetPlaybackRate(details.SampleRate); err != nil {
		return nil, err
	}

	samplerAdd := float32(pc.GetSamplerAdd(p, rs.GetSampleRate(), details.SampleRate))

	pan := rs.GetFinalPan()
	if bus != nil {
		next := bus.MixVoice(slot, pan, rs, out, pos, samplerAdd)
		return nil, rs.SetPos(next)
	}

	mixBuffer := details.Mix.NewMixBuffer(details.Samples)
	next, mixed := details.Mix.MixBlocks(mixBuffer, centerAheadPan, rs, out, pos, samplerAdd)
	if !mixed {
		stream := &mixer.Output{Input: rs, Output: out}
		sampler := sampling.NewSampler(stream, pos, samplerAdd)
		mixBuffer.MixInSample(mixing.SampleMixIn{
			Sample:    sampler,
			StaticVol: 1,
			PanMatrix: centerAheadPan,
			MixLen:    details.Samples,
		})
		next = sampler.GetPosition()
	}

	data := &mixing.Data{
		Data:       mixBuffer,
		PanMatrix:  details.Panmixer.GetMixingMatrix(pan, details.StereoSeparation),
		Volume:     volume.Volume(1.0),
		Pos:        0,
		SamplesLen: details.Samples,
	}

	// reflect the sampling position back to the voice
	if err := rs.SetPos(next); err != nil {
		return nil, err
	}

	return data, nil
}
