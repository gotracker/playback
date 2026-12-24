package component

import (
	"fmt"

	"github.com/gotracker/playback/index"
	waves "github.com/gotracker/playback/oscillator"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/tracing"
	"github.com/gotracker/playback/voice/autovibrato"
	"github.com/gotracker/playback/voice/oscillator"
	"github.com/gotracker/playback/voice/types"
)

// AutoVibratoModulator is a frequency (pitch) modulator
type AutoVibratoModulator[TPeriod types.Period] struct {
	settings autovibrato.AutoVibratoSettings[TPeriod]
	adjustIT itVibrato[TPeriod]
	unkeyed  struct {
		enabled bool
	}
	keyed struct {
		age      int
		phase    uint8
		depth    int
		wave     int
		released bool
	}
	autoVibrato oscillator.Oscillator
}

func (f *AutoVibratoModulator[TPeriod]) Setup(settings autovibrato.AutoVibratoSettings[TPeriod]) {
	f.settings = settings
	f.adjustIT = itVibratoFor(settings)
	f.unkeyed.enabled = f.settings.Enabled
	f.Reset()
}

func (f AutoVibratoModulator[TPeriod]) Clone() AutoVibratoModulator[TPeriod] {
	m := f
	if f.autoVibrato != nil {
		m.autoVibrato = f.autoVibrato.Clone()
	}
	return m
}

func (f AutoVibratoModulator[TPeriod]) CloneWithFactory(factory func(string) (oscillator.Oscillator, error)) AutoVibratoModulator[TPeriod] {
	clone := f.Clone()
	clone.settings.Factory = factory
	return clone
}

func (f *AutoVibratoModulator[TPeriod]) Reset() error {
	f.autoVibrato = nil
	if f.unkeyed.enabled && f.settings.Mode != autovibrato.FastTracker2 && f.settings.Mode != autovibrato.ModPlug {
		config := f.settings.AutoVibratoConfig
		if f.settings.Mode == autovibrato.ImpulseTracker {
			config.FactoryName = "autovibrato"
		}

		var err error
		f.autoVibrato, err = config.Generate(f.settings.Factory)
		if err != nil {
			return err
		}
	}

	return f.ResetAutoVibrato()
}

// SetEnabled sets the status of the AutoVibrato enablement flag
func (f *AutoVibratoModulator[TPeriod]) SetEnabled(enabled bool) {
	if enabled && !f.unkeyed.enabled {
		f.unkeyed.enabled = true
		f.Reset()
		return
	}

	f.unkeyed.enabled = enabled
}

// ResetAutoVibrato resets the current AutoVibrato
func (f *AutoVibratoModulator[TPeriod]) ResetAutoVibrato() error {
	if f.autoVibrato != nil {
		f.autoVibrato.HardReset()
	}

	f.keyed.age, f.keyed.depth, f.keyed.wave, f.keyed.phase = 0, 0, 0, 0
	f.keyed.released = false
	f.prepare()
	return nil
}

func (f *AutoVibratoModulator[TPeriod]) prepare() {
	if !f.unkeyed.enabled {
		return
	}

	switch f.settings.Mode {
	case autovibrato.ImpulseTracker:
		if f.settings.Rate == 0 || f.autoVibrato == nil {
			return
		}

		limit := (int(f.settings.Depth) & 127) * 256
		f.keyed.depth = min(f.keyed.depth+f.settings.Sweep, limit)
		f.keyed.wave = int(f.autoVibrato.GetWave(64))
		f.autoVibrato.Advance(f.settings.Rate)
	case autovibrato.ModPlug:
		f.keyed.depth = min(f.keyed.depth+2*f.settings.Sweep, int(f.settings.Depth)*256)
		f.keyed.phase += uint8(f.settings.Rate)
		f.keyed.wave, f.keyed.phase = waves.FT2AutoWave(f.settings.WaveformSelection, f.keyed.phase)
	case autovibrato.FastTracker2:
		limit := int(f.settings.Depth) * 256
		if f.settings.Sweep == 0 {
			f.keyed.depth = limit
		} else if !f.keyed.released && f.keyed.depth <= limit {
			f.keyed.depth += limit / f.settings.Sweep
		}

		f.keyed.phase += uint8(f.settings.Rate)
		f.keyed.wave, f.keyed.phase = waves.FT2AutoWave(f.settings.WaveformSelection, f.keyed.phase)
	}
}

func (f *AutoVibratoModulator[TPeriod]) Release() {
	if f.settings.Mode != autovibrato.FastTracker2 || f.keyed.released {
		return
	}

	f.keyed.released = true
	if f.settings.Sweep > 0 {
		limit := int(f.settings.Depth) * 256
		step := limit / f.settings.Sweep
		if f.keyed.age*step <= limit {
			f.keyed.depth = step
		}
	}
}

// IsAutoVibratoEnabled returns the status of the AutoVibrato enablement flag
func (f *AutoVibratoModulator[TPeriod]) IsAutoVibratoEnabled() bool {
	return f.unkeyed.enabled
}

func (f *AutoVibratoModulator[TPeriod]) AdjustITPitch(in TPeriod) (TPeriod, float64, error) {
	if !f.unkeyed.enabled || f.adjustIT == nil || in.IsInvalid() {
		return in, 1, nil
	}

	return f.adjustIT(f, in)
}

func (f *AutoVibratoModulator[TPeriod]) GetAdjustedPeriod(in TPeriod) (TPeriod, error) {
	if !f.unkeyed.enabled || f.settings.PC == nil {
		return in, nil
	}

	switch f.settings.Mode {
	case autovibrato.ImpulseTracker, autovibrato.ModPlug:
		pitch, _, err := f.AdjustITPitch(in)
		return pitch, err
	case autovibrato.FastTracker2:
		depth := min(f.keyed.depth, int(f.settings.Depth)*256)
		return f.settings.PC.AddDelta(in, period.Delta(-(f.keyed.wave*depth/256)/64))
	}

	if f.autoVibrato == nil {
		return in, nil
	}

	depth := f.settings.Depth
	if f.settings.Sweep > f.keyed.age {
		depth *= float32(f.keyed.age) / float32(f.settings.Sweep)
	}

	avDelta := f.autoVibrato.GetWave(depth)
	d := period.Delta(avDelta)
	return f.settings.PC.AddDelta(in, d)
}

// Advance advances the autoVibrato value by 1 tick
func (f *AutoVibratoModulator[TPeriod]) Advance() {
	if !f.unkeyed.enabled {
		return
	}

	f.keyed.age++
	if f.settings.Mode == autovibrato.Default && f.autoVibrato != nil {
		f.autoVibrato.Advance(f.settings.Rate)
	}

	f.prepare()
}

func (f AutoVibratoModulator[TPeriod]) DumpState(ch index.Channel, t tracing.Tracer, comment string) {
	t.TraceChannelWithComment(ch, fmt.Sprintf("enabled{%v} age{%v}",
		f.unkeyed.enabled,
		f.keyed.age,
	), "%s", comment)
}
