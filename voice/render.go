package voice

import (
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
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

func PrepareSample[TPeriod Period](source RenderSampler[TPeriod], pc period.PeriodConverter[TPeriod], details mixer.Details) (sampling.Pos, sampling.Increment, error) {
	pos, err := source.GetPos()
	if err != nil {
		return pos, 0, err
	}

	pitch, err := source.GetFinalPeriod()
	if err != nil {
		return pos, 0, err
	}

	if err := source.SetPlaybackRate(details.SampleRate); err != nil {
		return pos, 0, err
	}

	ratio := pc.GetSamplerAdd(pitch, source.GetSampleRate(), details.SampleRate)
	if fine, ok := source.(interface{ SamplePitchRatio() float64 }); ok {
		ratio *= fine.SamplePitchRatio()
	}

	step := sampling.NewIncrement(ratio)
	if pending, ok := source.(interface {
		PrepareSampleSwap(sampling.Pos, sampling.Increment, int)
	}); ok {
		pending.PrepareSampleSwap(pos, step, details.Samples)
	}

	return pos, step, nil
}

func SampleEndFrame(source any, pos sampling.Pos, step sampling.Increment, frames int) int {
	cut := 0
	if ramp, ok := source.(interface{ CutFrame() int }); ok {
		cut = ramp.CutFrame()
	}

	sample, ok := source.(interface{ SampleEnd() int })
	if !ok || step <= 0 {
		return cut
	}

	end := sample.SampleEnd()
	if end <= 0 || pos.Pos >= end || frames <= 0 {
		return cut
	}

	distance := uint64(end-pos.Pos)<<32 - uint64(pos.Phase())
	last := (distance - 1) / uint64(step)
	if last < uint64(frames) && (cut == 0 || last < uint64(cut)) {
		return int(last) + 1
	}

	return cut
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

	pos, samplerAdd, err := PrepareSample(rs, pc, details)
	if err != nil {
		return nil, err
	}

	if virtual {
		for range details.Samples {
			pos.Advance(samplerAdd)
		}

		return nil, rs.SetPos(pos)
	}

	pan := rs.GetFinalPan()
	if end := SampleEndFrame(rs, pos, samplerAdd, details.Samples); end > 0 {
		if sink, ok := out.(interface{ PrepareSampleEnd(int, panning.Position) }); ok {
			sink.PrepareSampleEnd(end, pan)
		}
	}

	if bus != nil {
		next := bus.MixVoiceFixed(slot, pan, rs, out, pos, samplerAdd)
		return nil, rs.SetPos(next)
	}

	data := details.PrepareVoiceData(pan)
	next := details.Mix.MixVoiceFixed(data.Data, centerAheadPan, rs, out, pos, samplerAdd)

	// reflect the sampling position back to the voice
	if err := rs.SetPos(next); err != nil {
		return nil, err
	}

	return data, nil
}
