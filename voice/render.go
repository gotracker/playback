package voice

import (
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/voice/mixer"
)

func RenderAndTick[TPeriod Period](in Voice, pc period.PeriodConverter[TPeriod], centerAheadPan panning.PanMixer, details mixer.Details, out mixer.ApplyFilter) (*mixing.Data, error) {
	return renderAndTick(in, pc, centerAheadPan, details, out, nil, 0, false)
}

// RenderStereoAndTick shares the premix path's voice lifetime and position updates.
func RenderStereoAndTick[TPeriod Period](in Voice, pc period.PeriodConverter[TPeriod],
	details mixer.Details, out mixer.ApplyFilter, bus *mixing.StereoMixer, slot int) error {
	_, err := renderAndTick(in, pc, nil, details, out, bus, slot, false)
	return err
}

func AdvanceAndTick[TPeriod Period](in Voice, pc period.PeriodConverter[TPeriod], details mixer.Details) error {
	_, err := renderAndTick(in, pc, nil, details, nil, nil, 0, true)
	return err
}

func renderAndTick[TPeriod Period](in Voice, pc period.PeriodConverter[TPeriod],
	centerAheadPan panning.PanMixer, details mixer.Details, out mixer.ApplyFilter,
	bus *mixing.StereoMixer, slot int, virtual bool) (*mixing.Data, error) {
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

	if stats := details.Telemetry; !virtual && stats != nil {
		if source, ok := in.(interface{ Underruns() uint64 }); ok {
			before := source.Underruns()
			defer func() { stats.Underruns += source.Underruns() - before }()
		}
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
	if virtual {
		for range details.Samples {
			pos.Add(samplerAdd)
		}

		return nil, rs.SetPos(pos)
	}

	pan := rs.GetFinalPan()
	if bus != nil {
		next := bus.MixVoice(slot, pan, rs, out, pos, samplerAdd)
		return nil, rs.SetPos(next)
	}

	data := details.PrepareData()
	next, mixed := details.Mix.MixBlocks(data.Data, centerAheadPan, rs, out, pos, samplerAdd)
	if !mixed {
		for idx := range data.Data {
			sample := out.ApplyFilter(rs.GetSample(next)).Apply(1)
			data.Data[idx].Accumulate(centerAheadPan.ApplyToMatrix(sample))
			next.Add(samplerAdd)
		}
	}

	data.Volume = 1
	if details.Buffer != nil {
		data.PanMatrix = details.Buffer.Pan.Set(details.Panmixer, pan, details.StereoSeparation)
	} else {
		data.PanMatrix = details.Panmixer.GetMixingMatrix(pan, details.StereoSeparation)
	}

	// reflect the sampling position back to the voice
	if err := rs.SetPos(next); err != nil {
		return nil, err
	}

	return data, nil
}
