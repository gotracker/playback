package component

import (
	"fmt"
	"math"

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

func itAutoSlide(base int64, delta int) int64 {
	coarse := int64(math.Round(65536 * math.Exp2(float64(delta/4)/192)))
	value := base * coarse >> 16
	if fine := delta % 4; fine != 0 {
		ratio := int64(math.Round(65536 * math.Exp2(float64(fine)/768)))
		value += (base * ratio >> 16) - base
	}

	return value
}

func (f *AutoVibratoModulator[TPeriod]) AdjustITPitch(in TPeriod) (TPeriod, float64, error) {
	if f.settings.Mode == autovibrato.ModPlug && f.unkeyed.enabled && !in.IsInvalid() {
		if pitch, ok := any(in).(period.Amiga); ok && pitch != 0 && f.settings.SampleRate > 0 {
			return in, modPlugPitchRatio(pitch, int64(f.settings.SampleRate), f.keyed.wave*f.keyed.depth/256), nil
		}
	}

	delta := f.keyed.wave * (f.keyed.depth / 256) / 64
	if !f.unkeyed.enabled || delta == 0 || f.settings.PC == nil || in.IsInvalid() {
		return in, 1, nil
	}

	switch pitch := any(in).(type) {
	case period.Hertz:
		fixed := min(max(itAutoSlide(int64(pitch)<<8, delta), 256), math.MaxInt32)
		whole := fixed >> 8
		return any(period.Hertz(whole)).(TPeriod), float64(fixed>>4) / float64(whole<<4), nil
	case period.Amiga:
		fixed := min(max(itAutoSlide(int64(pitch)<<8, -delta), 256), math.MaxUint16<<8)
		whole := fixed >> 8
		return any(period.Amiga(whole)).(TPeriod), float64(whole<<8) / float64(fixed), nil
	}

	adjusted, err := f.settings.PC.AddDelta(in, period.Delta(delta))
	ratio := float64(itAutoSlide(65536, delta)) / 65536
	return adjusted, ratio / math.Exp2(float64(delta)/768), err
}

func modPlugPitchRatio(pitch period.Amiga, rate int64, delta int) float64 {
	base := rate * 1712 * 16
	if delta == 0 || base < int64(pitch) {
		return 1
	}

	direction := -1
	if delta < 0 {
		delta, direction = -delta, 1
	}

	steps := delta >> 8
	first := int64(math.Round(65536 * math.Exp2(float64(direction*steps)/192)))
	second := int64(math.Round(65536 * math.Exp2(float64(direction*(steps+1))/192)))
	scale := first + (second-first)*int64((delta>>2)&63)/64
	fixed := max(1, int64(pitch)*scale/256)
	return float64(base*256/fixed) / float64(base/int64(pitch))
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
