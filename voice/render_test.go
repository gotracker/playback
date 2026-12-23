package voice

import (
	"errors"
	"testing"

	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/system"
	"github.com/gotracker/playback/tracing"
	"github.com/gotracker/playback/voice/mixer"
)

type stubPeriod float32

func (stubPeriod) IsInvalid() bool { return false }

type stubSystem struct{}

func (stubSystem) GetMaxPastNotesPerChannel() int     { return 0 }
func (stubSystem) GetCommonRate() frequency.Frequency { return 0 }

type stubPeriodConverter struct {
	samplerAdd float64
}

func (s stubPeriodConverter) GetSystem() system.System       { return stubSystem{} }
func (s stubPeriodConverter) GetPeriod(note.Note) stubPeriod { return 0 }
func (s stubPeriodConverter) PortaToNote(p stubPeriod, d period.Delta, target stubPeriod) (stubPeriod, error) {
	return p, nil
}
func (s stubPeriodConverter) PortaDown(p stubPeriod, d period.Delta) (stubPeriod, error) {
	return p, nil
}
func (s stubPeriodConverter) PortaUp(p stubPeriod, d period.Delta) (stubPeriod, error) { return p, nil }
func (s stubPeriodConverter) AddDelta(p stubPeriod, d period.Delta) (stubPeriod, error) {
	return p, nil
}
func (s stubPeriodConverter) GetSamplerAdd(p stubPeriod, _ frequency.Frequency, _ frequency.Frequency) float64 {
	return s.samplerAdd
}
func (s stubPeriodConverter) GetFrequency(p stubPeriod) frequency.Frequency {
	return frequency.Frequency(p)
}

type stubPanMatrix struct {
	factorL float32
	factorR float32
	calls   int
}

func (p *stubPanMatrix) ApplyToMatrix(mtx volume.Matrix) volume.Matrix {
	p.calls++
	out := mtx
	if out.Channels >= 1 {
		out.StaticMatrix[0] *= volume.Volume(p.factorL)
	}
	if out.Channels >= 2 {
		out.StaticMatrix[1] *= volume.Volume(p.factorR)
	}
	return out
}

func (p *stubPanMatrix) Apply(v volume.Volume) volume.Matrix {
	p.calls++
	return volume.Matrix{StaticMatrix: volume.StaticMatrix{v * volume.Volume(p.factorL), v * volume.Volume(p.factorR)}, Channels: 2}
}

type stubDetailPanMixer struct {
	matrix panning.PanMixer
	pan    panning.Position
	sep    float32
	calls  int
}

func (p *stubDetailPanMixer) GetMixingMatrix(pan panning.Position, sep float32) panning.PanMixer {
	p.calls++
	p.pan = pan
	p.sep = sep
	return p.matrix
}

func (p *stubDetailPanMixer) NumChannels() int { return 2 }

type stubFilter struct {
	calls    int
	endFrame int
}

func (f *stubFilter) PrepareSampleEnd(frames int, _ panning.Position) { f.endFrame = frames }

func (f *stubFilter) ApplyFilter(dry volume.Matrix) volume.Matrix {
	f.calls++
	out := dry
	for i := 0; i < out.Channels; i++ {
		out.StaticMatrix[i] *= 0.5
	}
	return out
}

type stubRenderSampler struct {
	done         bool
	active       bool
	muted        bool
	pos          sampling.Pos
	setPosValue  sampling.Pos
	sampleRate   frequency.Frequency
	playbackRate frequency.Frequency
	pan          panning.Position
	period       stubPeriod
	tickCount    int
	tickErr      error
	posErr       error
	end          int
	cut          int
	sampleCalls  []sampling.Pos
}

func (s *stubRenderSampler) SampleEnd() int                          { return s.end }
func (s *stubRenderSampler) CutFrame() int                           { return s.cut }
func (s *stubRenderSampler) Clone(_ bool) Voice                      { return s }
func (s *stubRenderSampler) DumpState(index.Channel, tracing.Tracer) {}
func (s *stubRenderSampler) Reset() error                            { return nil }

func (s *stubRenderSampler) SetPlaybackRate(rate frequency.Frequency) error {
	s.playbackRate = rate
	return nil
}

func (s *stubRenderSampler) Attack()  {}
func (s *stubRenderSampler) Release() {}
func (s *stubRenderSampler) Fadeout() {}
func (s *stubRenderSampler) Stop()    {}

func (s *stubRenderSampler) Tick() error {
	s.tickCount++
	return s.tickErr
}

func (s *stubRenderSampler) RowEnd() error { return nil }
func (s *stubRenderSampler) IsDone() bool  { return s.done }

func (s *stubRenderSampler) SetMuted(muted bool) error {
	s.muted = muted
	return nil
}

func (s *stubRenderSampler) IsMuted() bool                      { return s.muted }
func (s *stubRenderSampler) GetSampleRate() frequency.Frequency { return s.sampleRate }
func (s *stubRenderSampler) IsActive() bool                     { return s.active }

func (s *stubRenderSampler) SetPos(pos sampling.Pos) error {
	s.setPosValue = pos
	s.pos = pos
	return s.posErr
}

func (s *stubRenderSampler) GetPos() (sampling.Pos, error)       { return s.pos, nil }
func (s *stubRenderSampler) GetFinalPeriod() (stubPeriod, error) { return s.period, nil }
func (s *stubRenderSampler) GetFinalVolume() volume.Volume       { return 1 }
func (s *stubRenderSampler) GetFinalPan() panning.Position       { return s.pan }

func (s *stubRenderSampler) GetSample(pos sampling.Pos) volume.Matrix {
	s.sampleCalls = append(s.sampleCalls, pos)
	v := float32(pos.Pos + 1)
	return volume.Matrix{StaticMatrix: volume.StaticMatrix{volume.Volume(v), volume.Volume(-v)}, Channels: 2}
}

func TestVoiceTickErrors(t *testing.T) {
	failure := errors.New("tick failed")
	position := errors.New("cursor failed")
	source := &stubRenderSampler{active: true, tickErr: failure}
	converter := stubPeriodConverter{samplerAdd: 1}
	details := mixer.Details{SampleRate: 48000, Samples: 1, Mix: &mixing.Mixer{Channels: 2}, Panmixer: mixing.PanMixerStereo}
	data, err := RenderAndTick[stubPeriod](source, converter, &stubPanMatrix{}, details, &stubFilter{})
	if data != nil || err != failure || source.tickCount != 1 {
		t.Fatalf("premix: data %v, tick count %d, err %v",
			data,
			source.tickCount,
			err)
	}

	var bus mixing.StereoMixer
	bus.Begin(1, 1)
	if err := RenderStereoAndTick[stubPeriod](source, converter, details, &stubFilter{}, &bus, 0); err != failure || source.tickCount != 2 {
		t.Fatalf("stereo: tick count %d, err %v",
			source.tickCount,
			err)
	}

	source.posErr = position
	err = AdvanceAndTick[stubPeriod](source, converter, details)
	if !errors.Is(err, failure) || !errors.Is(err, position) || source.tickCount != 3 {
		t.Fatalf("virtual: tick count %d, err %v",
			source.tickCount,
			err)
	}
}

func TestLongSampleEnd(t *testing.T) {
	length := int64(1)<<32 + 5
	if int64(int(length)) != length {
		t.Skip("requires a 64-bit sample index")
	}

	source := &stubRenderSampler{end: int(length)}
	for _, reverse := range []bool{false, true} {
		var pos sampling.Pos
		if reverse {
			pos.Pos = source.end - 1
			pos.SetReverse(true)
		}

		if got := SampleEndFrame(source, pos, sampling.NewIncrement(1), 64); got != 0 {
			t.Fatalf("reverse %t: premature end at %d",
				reverse,
				got)
		}

		if got := SampleEndFrame(source, pos, 1, 64); got != 0 {
			t.Fatalf("reverse %t: overflowing quotient ended at %d",
				reverse,
				got)
		}

		if got := SampleEndFrame(source, pos, sampling.NewIncrement(1<<30), 64); got != 5 {
			t.Fatalf("reverse %t: large-step end at %d, want 5",
				reverse,
				got)
		}

		source.cut = 3
		if got := SampleEndFrame(source, pos, sampling.NewIncrement(1<<30), 64); got != 3 {
			t.Fatalf("reverse %t: early cut at %d, want 3",
				reverse,
				got)
		}

		source.cut = 0
	}
}

func TestLoopCutPosition(t *testing.T) {
	for _, stereo := range []bool{false, true} {
		source := &stubRenderSampler{active: true, cut: 46, pos: sampling.Pos{Pos: 62, Frac: 0.25, TrackLoopStep: true}}
		converter := stubPeriodConverter{samplerAdd: 0.25}
		details := mixer.Details{SampleRate: 48000, Samples: 909}
		sink := &stubFilter{}
		var err error
		if stereo {
			bus := &mixing.StereoMixer{}
			bus.Begin(details.Samples, 1)
			err = RenderStereoAndTick[stubPeriod](source, converter, details, sink, bus, 0)
		} else {
			details.Mix = &mixing.Mixer{Channels: 2}
			details.Panmixer = &stubDetailPanMixer{matrix: &stubPanMatrix{factorL: 1, factorR: 1}}
			_, err = RenderAndTick[stubPeriod](source, converter, &stubPanMatrix{}, details, sink)
		}

		if got := source.setPosValue; err != nil || sink.endFrame != 46 || got.Pos != 73 || got.Frac != 0.75 || got.PreviousForwardFrame() != 73 {
			t.Fatalf("stereo=%t end=%d pos=%+v err=%v",
				stereo,
				sink.endFrame,
				got,
				err)
		}
	}
}

func TestReverseSampleEnd(t *testing.T) {
	position := sampling.Pos{Pos: 7}
	position.SetPhase(^uint32(0))
	position.SetReverse(true)
	source := &stubRenderSampler{active: true, end: 8, pos: position}
	bus := &mixing.StereoMixer{}
	sink := &stubFilter{}
	for tick, want := range []int{0, 4} {
		bus.Begin(4, 1)
		err := RenderStereoAndTick[stubPeriod](source, stubPeriodConverter{samplerAdd: 1}, mixer.Details{SampleRate: 48000, Samples: 4}, sink, bus, 0)
		if err != nil || sink.endFrame != want {
			t.Fatalf("tick %d: end %d, want %d, err %v",
				tick,
				sink.endFrame,
				want,
				err)
		}
	}

	for _, reverse := range []bool{false, true} {
		for _, phase := range []uint32{0, 1, 1 << 31, ^uint32(0)} {
			for _, ratio := range []float64{0.5, 1, 1.25, 3} {
				start := sampling.Pos{Pos: 2}
				start.SetPhase(phase)
				start.SetReverse(reverse)
				step := sampling.NewIncrement(ratio)
				count := 0
				for cursor := start; cursor.Pos >= 0 && cursor.Pos < source.end; cursor.Advance(step) {
					count++
				}
				if got := SampleEndFrame(source, start, step, 16); got != count {
					t.Fatalf("reverse=%t phase=%x step=%g: end %d, want %d",
						reverse,
						phase,
						ratio,
						got,
						count)
				}
			}
		}
	}

	source.cut = 3
	if got := SampleEndFrame(source, position, sampling.NewIncrement(1), 8); got != 3 {
		t.Fatalf("earlier cut lost: %d",
			got)
	}
}

func TestVirtualAdvanceFallback(t *testing.T) {
	for _, bounce := range []bool{false, true} {
		for _, ratio := range []float64{0.75, 1.25, -0.25, 1 << 28} {
			start := sampling.Pos{Pos: 7}
			start.SetPhase(0xabcdef01)
			if bounce {
				start.SetPingPong(2, 9, true)
			} else {
				start.SetReverse(ratio > 0 && ratio < 2)
			}

			source := &stubRenderSampler{active: true, pos: start}
			details := mixer.Details{SampleRate: 48000, Samples: 27}
			want := start
			for range details.Samples {
				want.Advance(sampling.NewIncrement(ratio))
			}

			err := AdvanceAndTick[stubPeriod](source, stubPeriodConverter{samplerAdd: ratio}, details)
			if err != nil || source.pos != want || source.tickCount != 1 || len(source.sampleCalls) != 0 {
				t.Fatalf("bounce=%t step=%g: pos %+v, want %+v, err %v",
					bounce,
					ratio,
					source.pos,
					want,
					err)
			}
		}
	}
}

func BenchmarkVirtualAdvance(b *testing.B) {
	source := &stubRenderSampler{active: true}
	var converter period.PeriodConverter[stubPeriod] = stubPeriodConverter{samplerAdd: 44100.0 / 48000}
	details := mixer.Details{SampleRate: 48000, Samples: 960}
	b.ReportAllocs()
	for b.Loop() {
		if err := AdvanceAndTick(source, converter, details); err != nil {
			b.Fatal(err)
		}
	}
}

func TestRenderFixedPhase(t *testing.T) {
	scalar := &stubRenderSampler{active: true}
	virtual := &stubRenderSampler{active: true}
	bus := &mixing.StereoMixer{DisableBlockVoices: true}
	var raw int64
	for _, rate := range []int64{44100, 8363, 88200, 44100} {
		pc := stubPeriodConverter{samplerAdd: float64(rate) / 48000}
		for _, size := range []int{1, 127, 129, 5, 1023} {
			details := mixer.Details{SampleRate: 48000, Samples: size}
			bus.Begin(size, 1)
			scalar.sampleCalls = scalar.sampleCalls[:0]
			if err := RenderStereoAndTick[stubPeriod](scalar, pc, details, &stubFilter{}, bus, 0); err != nil {
				t.Fatal(err)
			}

			if err := AdvanceAndTick[stubPeriod](virtual, pc, details); err != nil {
				t.Fatal(err)
			}

			for _, pos := range scalar.sampleCalls {
				if pos.Pos != int(raw>>32) || pos.Phase() != uint32(raw) {
					t.Fatalf("rate %d at %v expected %d:%08x",
						rate,
						pos,
						raw>>32,
						uint32(raw))
				}

				raw += (rate << 32) / 48000
			}
			if len(scalar.sampleCalls) != size || scalar.pos != virtual.pos || scalar.pos.Phase() != uint32(raw) || len(virtual.sampleCalls) != 0 {
				t.Fatalf("rate %d size %d: scalar %v virtual %v",
					rate,
					size,
					scalar.pos,
					virtual.pos)
			}
		}
	}
}

type bareVoice struct{ ticked int }

func (b *bareVoice) Clone(_ bool) Voice                        { return b }
func (b *bareVoice) DumpState(index.Channel, tracing.Tracer)   {}
func (b *bareVoice) Reset() error                              { return nil }
func (b *bareVoice) SetPlaybackRate(frequency.Frequency) error { return nil }
func (b *bareVoice) Attack()                                   {}
func (b *bareVoice) Release()                                  {}
func (b *bareVoice) Fadeout()                                  {}
func (b *bareVoice) Stop()                                     {}
func (b *bareVoice) Tick() error                               { b.ticked++; return nil }
func (b *bareVoice) RowEnd() error                             { return nil }
func (b *bareVoice) IsDone() bool                              { return false }
func (b *bareVoice) SetMuted(bool) error                       { return nil }
func (b *bareVoice) IsMuted() bool                             { return false }
func (b *bareVoice) GetSampleRate() frequency.Frequency        { return 0 }

func TestRenderAndTickReturnsNilWhenDone(t *testing.T) {
	v := &stubRenderSampler{done: true}
	mix := mixing.Mixer{Channels: 2}
	details := mixer.Details{Mix: &mix}

	data, err := RenderAndTick[stubPeriod](v, stubPeriodConverter{samplerAdd: 1}, nil, details, &stubFilter{})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if data != nil {
		t.Fatalf("expected nil data when voice done")
	}
	if v.tickCount != 0 {
		t.Fatalf("tick should not run when IsDone")
	}
}

func TestRenderAndTickTicksNonRenderSampler(t *testing.T) {
	b := &bareVoice{}

	data, err := RenderAndTick[stubPeriod](b, stubPeriodConverter{samplerAdd: 1}, nil, mixer.Details{}, &stubFilter{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if data != nil {
		t.Fatalf("expected nil data for non-render sampler")
	}
	if b.ticked != 1 {
		t.Fatalf("tick should be called once, got %d", b.ticked)
	}
}

func TestRenderAndTickRendersAndUpdatesPosition(t *testing.T) {
	centerPan := &stubPanMatrix{factorL: 2, factorR: 3}
	panMixer := &stubDetailPanMixer{matrix: &stubPanMatrix{factorL: 1, factorR: 1}}
	filter := &stubFilter{}

	v := &stubRenderSampler{
		active:     true,
		pos:        sampling.Pos{Pos: 0, Frac: 0},
		sampleRate: 10,
		period:     stubPeriod(4),
		pan:        panning.Position{Angle: 0.1, Distance: 0.5},
	}

	mix := mixing.Mixer{Channels: 2}
	details := mixer.Details{
		Mix:              &mix,
		Panmixer:         panMixer,
		SampleRate:       20,
		StereoSeparation: 0.75,
		Samples:          2,
	}

	data, err := RenderAndTick[stubPeriod](v, stubPeriodConverter{samplerAdd: 1}, centerPan, details, filter)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if data == nil {
		t.Fatalf("expected data output")
	}

	if v.tickCount != 1 {
		t.Fatalf("tick should run once, got %d", v.tickCount)
	}
	if v.playbackRate != details.SampleRate {
		t.Fatalf("playback rate mismatch: got %v want %v", v.playbackRate, details.SampleRate)
	}
	if v.setPosValue != (sampling.Pos{Pos: 2, Frac: 0}) {
		t.Fatalf("expected position to update to Pos 2, got %+v", v.setPosValue)
	}

	if len(v.sampleCalls) != details.Samples {
		t.Fatalf("expected %d samples read, got %d", details.Samples, len(v.sampleCalls))
	}
	if v.sampleCalls[0].Pos != 0 || v.sampleCalls[1].Pos != 1 {
		t.Fatalf("unexpected sample positions: %+v", v.sampleCalls)
	}

	if filter.calls != details.Samples {
		t.Fatalf("filter should be applied per sample, got %d", filter.calls)
	}
	if centerPan.calls != details.Samples {
		t.Fatalf("pan matrix should apply per sample, got %d", centerPan.calls)
	}
	if panMixer.calls != 1 || panMixer.pan != v.pan || panMixer.sep != details.StereoSeparation {
		t.Fatalf("pan mixer should be invoked once with final pan: calls=%d pan=%+v sep=%v", panMixer.calls, panMixer.pan, panMixer.sep)
	}

	if data.PanMatrix != panMixer.matrix {
		t.Fatalf("pan matrix not propagated to output")
	}
	if data.SamplesLen != details.Samples {
		t.Fatalf("sample length mismatch: got %d want %d", data.SamplesLen, details.Samples)
	}
	if data.Volume != 1 {
		t.Fatalf("volume should default to 1, got %v", data.Volume)
	}

	if len(data.Data) != details.Samples {
		t.Fatalf("mixbuffer length mismatch: got %d", len(data.Data))
	}
	first := data.Data[0]
	second := data.Data[1]

	// first sample: dry {1,-1}, filter halves to {0.5,-0.5}, pan scales -> {1,-1.5}
	if first.StaticMatrix[0] != volume.Volume(1) || first.StaticMatrix[1] != volume.Volume(-1.5) {
		t.Fatalf("unexpected first sample mix: %+v", first.StaticMatrix)
	}
	// second sample: dry {2,-2}, filter halves to {1,-1}, pan scales -> {2,-3}
	if second.StaticMatrix[0] != volume.Volume(2) || second.StaticMatrix[1] != volume.Volume(-3) {
		t.Fatalf("unexpected second sample mix: %+v", second.StaticMatrix)
	}
}
