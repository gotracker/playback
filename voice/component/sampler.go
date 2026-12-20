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
	misses   uint64

	unkeyed struct {
		pos    sampling.Pos
		mixVol volume.Volume
	}
	keyed struct {
		loopsEnabled bool
	}

	slimKeyModulator
}

type SamplerSettings[TPeriod types.Period, TMixingVolume, TVolume types.Volume] struct {
	Sample             pcm.Sample
	DefaultVolume      TVolume
	MixVolume          TMixingVolume
	WholeLoop          loop.Loop
	SustainLoop        loop.Loop
	CubicInterpolation bool
}

// Setup sets up the sampler
func (s *Sampler[TPeriod, TMixingVolume, TVolume]) Setup(settings SamplerSettings[TPeriod, TMixingVolume, TVolume]) {
	if settings.WholeLoop == nil {
		settings.WholeLoop = &loop.Disabled{}
	}

	if settings.SustainLoop == nil {
		settings.SustainLoop = &loop.Disabled{}
	}

	s.settings = settings
	s.reader = pcm.NewFrameReader(settings.Sample)
	s.misses = 0
	s.unkeyed.pos = sampling.Pos{}
	s.unkeyed.mixVol = settings.MixVolume.ToVolume()
	s.Reset()
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) Reset() {
	s.keyed.loopsEnabled = false
}

func (s Sampler[TPeriod, TMixingVolume, TVolume]) Clone() Voicer[TPeriod, TMixingVolume, TVolume] {
	m := s
	m.reader = pcm.NewFrameReader(s.settings.Sample)
	m.misses = 0
	return &m
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) Underruns() uint64 { return s.misses }

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) CanSkipSamples() bool {
	reader, ok := s.reader.(interface{ CanSkipSamples() bool })
	return ok && reader.CanSkipSamples()
}

// SetPos sets the current position of the sampler in the pcm data (and loops)
func (s *Sampler[TPeriod, TMixingVolume, TVolume]) SetPos(pos sampling.Pos) {
	s.unkeyed.pos = pos
}

// GetPos returns the current position of the sampler in the pcm data (and loops)
func (s Sampler[TPeriod, TMixingVolume, TVolume]) GetPos() sampling.Pos {
	return s.unkeyed.pos
}

// Attack sets the key-on value (for loop processing)
func (s *Sampler[TPeriod, TMixingVolume, TVolume]) Attack() {
	s.slimKeyModulator.Attack()
	s.keyed.loopsEnabled = true
}

// Release releases the key-on value (for loop processing)
func (s *Sampler[TPeriod, TMixingVolume, TVolume]) Release() {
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
	if s.settings.Sample == nil {
		return 0
	}

	return s.settings.Sample.Channels()
}

// GetSample returns a multi-channel sample at the specified position
func (s *Sampler[TPeriod, TMixingVolume, TVolume]) GetSample(pos sampling.Pos) volume.Matrix {
	v0 := s.getConvertedSample(pos.Pos)
	if v0.Channels == 0 {
		return volume.Matrix{Channels: s.GetNumChannels()}
	}

	if pos.Frac == 0 {
		return v0.Apply(s.unkeyed.mixVol)
	}

	v1 := s.getConvertedSample(pos.Pos + 1)
	if v1.Channels == 0 {
		return volume.Matrix{Channels: v0.Channels}
	}

	if s.settings.CubicInterpolation && pos.Frac > 0 {
		prev := s.getConvertedSample(max(0, pos.Pos-1))
		next := s.getConvertedSample(pos.Pos + 2)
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

	lerped := v0.Lerp(v1, pos.Frac)
	return lerped.Apply(s.unkeyed.mixVol)
}

func catmullRom(prev, start, end, next volume.Volume, frac float32) volume.Volume {
	phase := volume.Volume(frac)
	curve := 2*prev - 5*start + 4*end - next
	slope := 3*(start-end) + next - prev
	return start + .5*phase*(end-prev+phase*(curve+phase*slope))
}

func (s Sampler[TPeriod, TMixingVolume, TVolume]) canLoop() bool {
	if s.keyed.loopsEnabled {
		return (s.keyOn && s.settings.SustainLoop.Enabled()) || s.settings.WholeLoop.Enabled()
	}

	return false
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) getConvertedSample(pos int) volume.Matrix {
	if s.settings.Sample == nil {
		return volume.Matrix{}
	}

	sl := s.settings.Sample.Length()
	looped := false
	if s.canLoop() {
		// Always run through the loop calculator when looping is enabled so we never
		// read past the loop end and drag in post-loop garbage.
		pos, looped = loop.CalcLoopPos(s.settings.WholeLoop, s.settings.SustainLoop, pos, sl, s.keyOn)
	}

	fadeout := false
	fadeoutLen := 0
	if pos >= sl && !looped {
		fadeoutLen = pos - sl
		pos = sl - 1
		fadeout = true
	}

	if pos < 0 || pos >= sl {
		return volume.Matrix{}
	}

	data, err := s.reader.ReadFrame(pos)
	if err != nil {
		if err == pcm.ErrUnderrun {
			s.misses++
		}

		return volume.Matrix{}
	}

	if !fadeout {
		return data
	}
	if fadeoutLen >= 32 {
		return data.Apply(0)
	}

	atten := volume.Volume(1) / volume.Volume(int(1<<fadeoutLen))
	return data.Apply(atten)
}

func (s Sampler[TPeriod, TMixingVolume, TVolume]) DumpState(ch index.Channel, t tracing.Tracer, comment string) {
	t.TraceChannelWithComment(ch, fmt.Sprintf("pos{%v} loopsEnabled{%v}",
		s.unkeyed.pos,
		s.keyed.loopsEnabled,
	), "%s", comment)
}
