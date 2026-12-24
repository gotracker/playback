package component

import (
	"fmt"

	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/tracing"
	"github.com/gotracker/playback/voice/loop"
	"github.com/gotracker/playback/voice/pcm"
	"github.com/gotracker/playback/voice/types"
)

// Sampler is a sampler component
type Sampler[TPeriod types.Period, TMixingVolume, TVolume types.Volume] struct {
	settings SamplerSettings[TPeriod, TMixingVolume, TVolume]
	reader   pcm.FrameReader
	readErr  error
	misses   uint64
	paula    *sampling.Paula

	unkeyed struct {
		pos    sampling.Pos
		mixVol volume.Volume
	}
	keyed struct {
		loopsEnabled bool
		wrappedStart bool
	}

	slimKeyModulator
}

// Setup sets up the sampler
func (s *Sampler[TPeriod, TMixingVolume, TVolume]) Setup(settings SamplerSettings[TPeriod, TMixingVolume, TVolume]) {
	if settings.WholeLoop == nil {
		settings.WholeLoop = &loop.Disabled{}
	}

	if settings.SustainLoop == nil {
		settings.SustainLoop = &loop.Disabled{}
	}

	if settings.InstrumentResampler != nil && !settings.Resampler.OverridesMetadata() {
		settings.Resampler = settings.InstrumentResampler
		settings.Paula = nil
	}

	if settings.Resampler != nil {
		settings.CubicInterpolation = settings.Resampler.Mode() == sampling.Cubic
	}

	settings.DownmixToMono = settings.DownmixToMono && settings.Sample != nil && settings.Sample.Channels() > 1
	s.settings = settings
	s.paula = nil
	if settings.Paula != nil && settings.Paula.Model != sampling.PaulaOff {
		s.paula = new(sampling.Paula)
	}

	s.reader = pcm.NewFrameReader(settings.Sample)
	s.readErr = nil
	s.misses = 0
	s.unkeyed.pos = sampling.Pos{}
	s.unkeyed.mixVol = settings.MixVolume.ToVolume()
	s.Reset()
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) WrappedLoopStart() bool {
	forward, ok := s.activeLoop().(*loop.Normal)
	if !ok || s.settings.Sample == nil || forward.Length() <= 0 {
		return false
	}

	frame, wrapped := forward.CalcPos(s.unkeyed.pos.PreviousForwardFrame(), s.settings.Sample.Length())
	return wrapped && frame-forward.Begin < loop.LookaheadFrames
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) AlignPortaLoop() {
	pos := &s.unkeyed.pos
	forward, ok := s.activeLoop().(*loop.Normal)
	if !ok || !pos.TrackLoopStep || pos.IsReverse() || pos.Pos < forward.End || forward.Length() <= 0 {
		return
	}

	boundary := pos.Pos - (pos.Pos-forward.End)%forward.Length()
	if pos.PreviousForwardFrame() < boundary {
		pos.Pos = forward.Begin
	}
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) SetWrappedLoopStart(wrapped bool) {
	s.keyed.wrappedStart = false
	if wrapped {
		switch active := s.settings.WholeLoop.(type) {
		case *loop.Normal:
			s.keyed.wrappedStart = active.Begin == 0 && active.End > loop.LookaheadFrames
		case *loop.PingPong:
			s.keyed.wrappedStart = active.Begin == 0 && active.End > loop.LookaheadFrames
		}
	}
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) Reset() {
	s.keyed.loopsEnabled = false
	s.keyed.wrappedStart = false
}

func (s Sampler[TPeriod, TMixingVolume, TVolume]) Clone() Voicer[TPeriod, TMixingVolume, TVolume] {
	return s.CloneInto(nil)
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) CloneInto(dst *Sampler[TPeriod, TMixingVolume, TVolume]) *Sampler[TPeriod, TMixingVolume, TVolume] {
	if dst == nil || dst == s {
		dst = new(Sampler[TPeriod, TMixingVolume, TVolume])
	}

	*dst = *s
	dst.reader = pcm.NewFrameReader(s.settings.Sample)
	if s.paula != nil {
		state := *s.paula
		dst.paula = &state
	}

	dst.readErr = nil
	dst.misses = 0
	return dst
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) takeSampleError() error {
	err := s.readErr
	s.readErr = nil
	return err
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) Underruns() uint64 { return s.misses }

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) InterpolationCost() int {
	switch {
	case s.paula != nil || s.settings.Resampler.Mode() >= sampling.SINC8LP:
		return 4
	case s.settings.CubicInterpolation:
		return 2
	default:
		return 1
	}
}

func InterpolationCost(source any) int {
	if sampler, ok := source.(interface{ InterpolationCost() int }); ok {
		return sampler.InterpolationCost()
	}

	return 1
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) SampleEnd() int {
	if s.settings.Sample == nil || s.activeLoop() != nil {
		return 0
	}

	return s.settings.Sample.Length()
}

func SampleEnd(source any) int {
	if current, ok := source.(interface{ SampleEnd() int }); ok {
		return current.SampleEnd()
	}

	return 0
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) SampleEnded() bool {
	pos := s.unkeyed.pos.Pos
	return s.settings.Sample == nil || s.activeLoop() == nil && (pos < 0 || pos >= s.settings.Sample.Length())
}

func SampleEnded(source any) bool {
	current, ok := source.(interface{ SampleEnded() bool })
	return ok && current.SampleEnded()
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) CanSkipSamples() bool {
	if s.paula != nil {
		return false
	}

	return CanSkipSamples(s.reader)
}

// SetPos sets the current position of the sampler in the pcm data (and loops)
func (s *Sampler[TPeriod, TMixingVolume, TVolume]) SetPos(pos sampling.Pos) {
	s.unkeyed.pos = pos
	if s.keyed.wrappedStart && (pos.Pos >= loop.LookaheadFrames || pos.IsReverse()) {
		s.keyed.wrappedStart = false
	}
}

// GetPos returns the current position of the sampler in the pcm data (and loops)
func (s Sampler[TPeriod, TMixingVolume, TVolume]) GetPos() sampling.Pos {
	pos := s.unkeyed.pos
	active := s.activeLoop()
	normal, forward := active.(*loop.Normal)
	pos.TrackLoopStep = forward && s.settings.IntegerLinear
	if bounce, ok := active.(*loop.PingPong); ok {
		pos.SetPingPongMode(bounce.Begin, bounce.End, bounce.IT, bounce.Imprecise)
	} else if forward && pos.IsReverse() && s.settings.Sample != nil {
		pos.SetReverseLoop(normal.Begin, min(normal.End, s.settings.Sample.Length()))
	} else {
		reverse := pos.IsReverse()
		pos.SetPingPong(0, 0, false)
		pos.SetReverse(reverse)
	}

	return pos
}

// Attack sets the key-on value (for loop processing)
func (s *Sampler[TPeriod, TMixingVolume, TVolume]) Attack() {
	if s.paula != nil {
		s.paula.Reset()
	}

	if s.settings.IntegerLinear && s.WrappedLoopStart() {
		s.SetWrappedLoopStart(true)
	}

	s.slimKeyModulator.Attack()
	s.keyed.loopsEnabled = true
}

// Release releases the key-on value (for loop processing)
func (s *Sampler[TPeriod, TMixingVolume, TVolume]) Release() {
	if s.keyOn && s.keyed.loopsEnabled && s.settings.SustainLoop.Enabled() && s.settings.Sample != nil {
		pos := &s.unkeyed.pos
		if sustain, ok := s.settings.SustainLoop.(*loop.Normal); ok && pos.IsReverse() {
			if whole, ok := s.settings.WholeLoop.(*loop.Normal); ok && sustain.Begin == whole.Begin && sustain.End == whole.End {
				s.slimKeyModulator.Release()
				return
			}
		}

		pos.SetPingPong(0, 0, false)
		length := s.settings.Sample.Length()
		active := s.settings.SustainLoop
		physical := loop.Tap(active, pos.Pos, 0, length)
		if _, ok := active.(*loop.PingPong); ok && pos.Phase() != 0 {
			next := loop.Tap(active, pos.Pos, 1, length)
			if next < physical {
				physical = next
				pos.SetPhase(-pos.Phase())
			} else if next == physical {
				pos.SetPhase(0)
			}
		}

		pos.Pos = physical
		if whole := s.settings.WholeLoop; whole.Enabled() {
			pos.Pos, _ = whole.CalcPos(physical, length)
		}
	}

	s.slimKeyModulator.Release()
}

// Fadeout disables the loops (for loop processing)
func (s *Sampler[TPeriod, TMixingVolume, TVolume]) Fadeout() {
	s.keyed.loopsEnabled = false
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) DeferredAttack() {
	// does nothing
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) DeferredRelease() {
	// does nothing
}

func (s Sampler[TPeriod, TMixingVolume, TVolume]) GetDefaultVolume() TVolume {
	return s.settings.DefaultVolume
}

func (s Sampler[TPeriod, TMixingVolume, TVolume]) GetNumChannels() int {
	if s.settings.DownmixToMono {
		return 1
	}

	if s.settings.Sample == nil {
		return 0
	}

	return s.settings.Sample.Channels()
}

// GetSample returns a multi-channel sample at the specified position
func (s *Sampler[TPeriod, TMixingVolume, TVolume]) GetSample(pos sampling.Pos) volume.Matrix {
	if s.settings.Sample == nil {
		return volume.Matrix{}
	}

	active := s.activeLoop()
	length := s.settings.Sample.Length()
	if active == nil && (pos.Pos < 0 || pos.Pos >= length) {
		return volume.Matrix{Channels: s.GetNumChannels()}
	}

	mode := s.settings.Resampler.Mode()
	if s.keyed.wrappedStart && active == s.settings.WholeLoop && pos.Pos >= 0 && pos.Pos < loop.LookaheadFrames && pos.Pos < active.Length()-loop.LookaheadFrames {
		pos.Pos += active.Length()
	} else if s.settings.CubicInterpolation || mode >= sampling.SINC8LP {
		pos.Pos, pos.Frac = pos.InterpolationPosition()
	}

	read := func(delta int) volume.Matrix {
		return s.getConvertedSample(loop.Tap(active, pos.Pos, delta, length), length)
	}

	if pos.UseNearest() && s.paula == nil {
		frame := read(int(pos.Phase() >> 31))
		if frame.Channels == 0 {
			return volume.Matrix{Channels: s.GetNumChannels()}
		}

		return frame.Apply(s.unkeyed.mixVol)
	}

	if s.paula != nil {
		end := length
		if active != nil {
			end = 0
		}

		value := s.paula.Sample(*s.settings.Paula, pos, end, read) * s.unkeyed.mixVol
		result := volume.Matrix{Channels: s.GetNumChannels()}
		for channel := range result.Channels {
			result.Set(channel, value)
		}

		return result
	}

	if mode >= sampling.SINC8LP {
		var taps [8]volume.Matrix
		for index := range taps {
			taps[index] = read(index - 3)
			if taps[index].Channels == 0 {
				return volume.Matrix{Channels: s.GetNumChannels()}
			}
		}

		return s.settings.Resampler.Filter(pos, &taps).Apply(s.unkeyed.mixVol)
	}

	v0 := read(0)
	if v0.Channels == 0 {
		return volume.Matrix{Channels: s.GetNumChannels()}
	}

	if pos.Frac == 0 || mode == sampling.Nearest {
		return v0.Apply(s.unkeyed.mixVol)
	}

	v1 := read(1)
	if v1.Channels == 0 {
		return volume.Matrix{Channels: v0.Channels}
	}

	if s.settings.CubicInterpolation && pos.Frac > 0 {
		prev := read(-1)
		next := read(2)
		if prev.Channels == 0 || next.Channels == 0 {
			return volume.Matrix{Channels: v0.Channels}
		}

		if prev.Channels == v0.Channels && v1.Channels == v0.Channels && next.Channels == v0.Channels {
			for channel := range v0.Channels {
				v0.Set(channel, catmullRom(prev.Get(channel), v0.Get(channel), v1.Get(channel), next.Get(channel), pos.Frac))
			}

			return v0.Apply(s.unkeyed.mixVol)
		}
	}

	if s.settings.IntegerLinear && v0.Channels == v1.Channels {
		for channel := range v0.Channels {
			v0.Set(channel, integerLinear(v0.Get(channel), v1.Get(channel), pos.Phase()))
		}

		return v0.Apply(s.unkeyed.mixVol)
	}

	lerped := v0.Lerp(v1, pos.Frac)
	return lerped.Apply(s.unkeyed.mixVol)
}

func integerLinear(start, end volume.Volume, phase uint32) volume.Volume {
	const sampleUnit = 1 << 15
	fraction := int64(phase >> 18)
	delta := int64((end - start) * sampleUnit)
	return start + volume.Volume(fraction*delta/(1<<14))/sampleUnit
}

func catmullRom(prev, start, end, next volume.Volume, frac float32) volume.Volume {
	phase := volume.Volume(frac)
	curve := 2*prev - 5*start + 4*end - next
	slope := 3*(start-end) + next - prev
	return start + .5*phase*(end-prev+phase*(curve+phase*slope))
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) activeLoop() loop.Loop {
	if !s.keyed.loopsEnabled {
		return nil
	}

	active := s.settings.WholeLoop
	if s.keyOn && s.settings.SustainLoop.Enabled() {
		active = s.settings.SustainLoop
	}

	if pos := s.unkeyed.pos; pos.IsReverse() {
		switch current := active.(type) {
		case *loop.Normal:
			if pos.Pos < current.Begin {
				return nil
			}
		case *loop.PingPong:
			if pos.Pos < current.Begin {
				return nil
			}
		}
	}

	if !active.Enabled() {
		return nil
	}

	return active
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) getConvertedSample(pos, length int) volume.Matrix {
	if pos < 0 || pos >= length {
		return volume.Matrix{}
	}

	data, err := s.reader.ReadFrame(pos)
	if err != nil {
		if err == pcm.ErrUnderrun {
			s.misses++
		} else if s.readErr == nil {
			s.readErr = err
		}

		return volume.Matrix{}
	}

	if s.settings.DownmixToMono {
		return data.AsMono()
	}

	return data
}

func (s Sampler[TPeriod, TMixingVolume, TVolume]) DumpState(ch index.Channel, t tracing.Tracer, comment string) {
	t.TraceChannelWithComment(ch, fmt.Sprintf("pos{%v} loopsEnabled{%v}",
		s.unkeyed.pos,
		s.keyed.loopsEnabled,
	), "%s", comment)
}
