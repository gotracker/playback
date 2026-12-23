package component

import (
	"fmt"
	"sort"

	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/tracing"
	"github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/envelope"
	"github.com/gotracker/playback/voice/loop"
)

// Envelope is an envelope component interface
type Envelope interface {
	//Init(env *envelope.Envelope)
	SetEnabled(enabled bool)
	IsEnabled() bool
	Reset()
	Advance()
}

// baseEnvelope is a basic modulation envelope
type baseEnvelope[TIn, TOut any] struct {
	settings EnvelopeSettings[TIn, TOut]
	updater  func(TIn, TIn, float64) TOut
	unkeyed  struct{}
	keyed    struct {
		active     bool
		pos        int
		done       bool
		applied    TOut
		hasApplied bool
	}
	value TOut

	slimKeyModulator
}

type EnvelopeMode uint8

const (
	EnvelopeDefault EnvelopeMode = iota
	EnvelopeFT2Volume
	EnvelopeFT2Pan
)

type EnvelopeSettings[TIn, TOut any] struct {
	envelope.Envelope[TIn]
	Mode       EnvelopeMode
	OnFinished voice.Callback
}

type ScaledEnvelope[T ~uint8 | ~int8] struct {
	baseEnvelope[T, int]
	scale int
}

func (e *ScaledEnvelope[T]) Setup(data envelope.Envelope[T], scale int) {
	e.SetupWithSettings(EnvelopeSettings[T, int]{Envelope: data}, scale)
}

func (e *ScaledEnvelope[T]) SetupWithSettings(settings EnvelopeSettings[T, int], scale int) {
	if e.updater == nil || e.scale != scale {
		e.scale = scale
		e.updater = func(start, end T, fraction float64) int {
			fixed := int(start)*1024 + int(fraction*float64((int(end)-int(start))*1024))
			return (fixed*scale + 512) >> 10
		}
	}

	e.baseEnvelope.Setup(settings)
}

func (e *ScaledEnvelope[T]) SetupLinear(settings EnvelopeSettings[T, int], scale int) {
	e.scale = 0
	e.updater = func(start, end T, fraction float64) int {
		return (int(start) + int(fraction*float64(int(end)-int(start)))) * scale
	}

	e.baseEnvelope.Setup(settings)
}

func (e ScaledEnvelope[T]) Clone(onFinished voice.Callback) ScaledEnvelope[T] {
	e.baseEnvelope = e.baseEnvelope.Clone(onFinished)
	return e
}

func (e *baseEnvelope[TIn, TOut]) Setup(settings EnvelopeSettings[TIn, TOut]) {
	e.settings = settings
	e.Reset()
}

func (e *baseEnvelope[TIn, TOut]) ReplaceEnvelope(data envelope.Envelope[TIn]) {
	e.settings.Envelope = data
	e.ensureDefaults()
	e.keyed.active = data.Enabled
	e.keyed.hasApplied = false
	e.keyed.done = len(data.Values) == 0
	active := e.settings.Loop
	if e.keyOn && e.settings.Sustain.Enabled() {
		active = e.settings.Sustain
	}

	if normal, ok := active.(*loop.Normal); ok && e.keyed.pos >= normal.End {
		e.keyed.pos = normal.Begin
	} else {
		e.keyed.pos = min(e.keyed.pos, e.settings.Length)
	}

	e.updateValue()
}

func (e baseEnvelope[TIn, TOut]) Clone(onFinished voice.Callback) baseEnvelope[TIn, TOut] {
	e.settings.OnFinished = onFinished
	e.ensureDefaults()
	return e
}

// Reset resets the state to defaults based on the envelope provided
func (e *baseEnvelope[TIn, TOut]) Reset() error {
	e.keyed.active = e.settings.Enabled
	return e.stateReset()
}

func (e *baseEnvelope[TIn, TOut]) ensureDefaults() {
	if e.settings.Envelope.Loop == nil {
		e.settings.Envelope.Loop = &loop.Disabled{}
	}

	if e.settings.Envelope.Sustain == nil {
		e.settings.Envelope.Sustain = &loop.Disabled{}
	}

	if e.settings.Envelope.Length < 0 {
		e.settings.Envelope.Length = 0
	}
}

func (e baseEnvelope[TIn, TOut]) loopPos(pos int, keyOn bool) (int, bool) {
	if normal, ok := e.settings.Loop.(*loop.Normal); ok && !keyOn && pos >= normal.End {
		return normal.Begin, true
	}

	return loop.CalcLoopPos(e.settings.Envelope.Loop, e.settings.Envelope.Sustain, pos, e.settings.Envelope.Length, keyOn)
}

func (e baseEnvelope[TIn, TOut]) CanLoop() bool {
	return e.settings.Loop != nil && e.settings.Loop.Enabled()
}

func (e *baseEnvelope[TIn, TOut]) AtFinalTick() bool {
	return e.keyed.active && !e.keyed.done && e.keyed.pos == e.settings.Length && !e.CanLoop() && !(e.keyOn && e.HasSustain())
}

func (e baseEnvelope[TIn, TOut]) HasSustain() bool {
	return e.settings.Sustain != nil && e.settings.Sustain.Enabled()
}

// SetEnabled sets the enabled flag for the envelope
func (e *baseEnvelope[TIn, TOut]) SetEnabled(enabled bool) error {
	e.keyed.active = enabled
	return e.updateValue()
}

// IsEnabled returns the enabled flag for the envelope
func (e baseEnvelope[TIn, TOut]) IsEnabled() bool {
	return e.keyed.active
}

func (e baseEnvelope[TIn, TOut]) IsDone() bool {
	return e.keyed.done
}

// GetCurrentValue returns the current cached envelope value
func (e baseEnvelope[TIn, TOut]) GetCurrentValue() TOut {
	return e.value
}

func (e baseEnvelope[TIn, TOut]) AppliedValue(neutral TOut) TOut {
	if e.keyed.active && len(e.settings.Values) != 0 {
		return e.value
	}

	if e.keyed.hasApplied {
		return e.keyed.applied
	}

	return neutral
}

// SetEnvelopePosition sets the current position in the envelope
func (e *baseEnvelope[TIn, TOut]) SetEnvelopePosition(pos int) (voice.Callback, error) {
	if e.settings.Mode != EnvelopeDefault {
		e.keyed.done = len(e.settings.Values) == 0
		e.keyed.pos = max(0, min(pos, e.settings.Length))
		return nil, e.updateValue()
	}

	prev := e.keyed.active
	e.keyed.active = true
	e.keyed.done = false
	e.stateReset()
	// XXX: this is gross, but currently the most optimal way to find the correct position
	for i := 0; i < pos; i++ {
		if doneCB := e.Advance(); doneCB != nil {
			return doneCB, nil
		}
	}
	e.keyed.active = prev
	return nil, nil
}

func (e baseEnvelope[TIn, TOut]) GetEnvelopePosition() int {
	return e.keyed.pos
}

func (e *baseEnvelope[TIn, TOut]) AttackAt(previous int) {
	e.Attack()
	e.keyed.hasApplied = false
	e.keyed.done = len(e.settings.Values) == 0
	e.keyed.pos = 0
	if e.settings.Carry {
		e.keyed.pos = min(previous, e.settings.Length)
	}

	e.updateValue()
}

// Advance advances the envelope state 1 tick and calculates the current envelope value
func (e *baseEnvelope[TIn, TOut]) Advance() voice.Callback {
	var doneCB voice.Callback
	if done := e.stateAdvance(e.keyOn); done {
		doneCB = e.settings.OnFinished
	}
	return doneCB
}

func (e baseEnvelope[TIn, TOut]) DumpState(ch index.Channel, t tracing.Tracer, comment string) {
	t.TraceChannelWithComment(ch, fmt.Sprintf("active{%v} pos{%v} stopped{%v} value{%v}",
		e.keyed.active,
		e.keyed.pos,
		e.keyed.done,
		e.value,
	), "%s", comment)
}

func (e *baseEnvelope[TIn, TOut]) stateReset() error {
	e.keyed.hasApplied = false
	e.keyed.pos = 0
	e.keyed.done = len(e.settings.Values) == 0
	e.ensureDefaults()
	return e.updateValue()
}

func (e *baseEnvelope[TIn, TOut]) updateValue() error {
	if !e.keyed.active || e.keyed.done {
		return nil
	}

	nPoints := len(e.settings.Envelope.Values)

	if nPoints == 0 {
		return nil
	}

	curTick := e.keyed.pos
	vals := e.settings.Envelope.Values
	curIdx := sort.Search(len(vals), func(i int) bool { return vals[i].Pos >= curTick })
	if curIdx == nPoints || vals[curIdx].Pos > curTick {
		curIdx--
	}

	if curIdx < 0 {
		curIdx = 0
	} else if curIdx >= nPoints {
		curIdx = nPoints - 1
	}

	nextIdx := curIdx + 1
	if nextIdx >= nPoints {
		e.value = e.updater(vals[curIdx].Y, vals[curIdx].Y, 0)
		return nil
	}

	cur := vals[curIdx]
	next := vals[nextIdx]

	t := float64(0)
	if cur.Length > 0 && curTick >= cur.Pos {
		if tl := curTick - cur.Pos; tl > 0 {
			t = max(min(float64(tl)/float64(cur.Length), 1), 0)
		}
	}

	e.value = e.updater(cur.Y, next.Y, t)
	return nil
}

func (e *baseEnvelope[TIn, TOut]) stateAdvance(keyOn bool) bool {
	if !e.keyed.active || e.keyed.done {
		return false
	}

	e.keyed.applied, e.keyed.hasApplied = e.value, true

	e.prevKeyOn = keyOn
	next := e.keyed.pos + 1
	var pos int
	var looped bool
	if e.settings.Mode == EnvelopeDefault {
		pos, looped = e.loopPos(next, keyOn)
	} else {
		pos = next
		sustain, hasSustain := e.settings.Sustain.(*loop.Normal)
		if normal, ok := e.settings.Loop.(*loop.Normal); ok && pos == normal.End {
			escape := hasSustain && !keyOn && normal.End == sustain.Begin
			if !escape {
				pos, looped = normal.Begin, true
			}
		}

		if hasSustain && keyOn && pos == sustain.End {
			pos, looped = sustain.Begin, true
			if e.settings.Mode == EnvelopeFT2Pan {
				e.keyed.done = true
			}
		}
	}

	if next > e.settings.Length && !looped {
		e.keyed.done = true
		return true
	}

	e.keyed.pos = pos
	e.updateValue()
	return false
}
