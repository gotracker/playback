package component

import (
	"testing"

	"github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/envelope"
	"github.com/gotracker/playback/voice/loop"
)

func TestScaledEnvelopeClone(t *testing.T) {
	data := envelope.Envelope[int8]{
		Enabled: true,
		Length:  4,
		Values:  []envelope.Point[int8]{{Length: 4}, {Pos: 4, Y: 8}},
	}

	var current ScaledEnvelope[int8]
	current.Setup(data, 4)
	current.Attack()
	past := current.Clone(nil)
	current.Setup(data, 8)
	current.Attack()
	current.Advance()
	past.Advance()
	if current.GetCurrentValue() != 16 || past.GetCurrentValue() != 8 {
		t.Fatalf("current %d, past note %d",
			current.GetCurrentValue(),
			past.GetCurrentValue())
	}
}

func TestEnvelopeSustainCursor(t *testing.T) {
	for _, end := range []int{8, 9, 12} {
		var env VolumeEnvelope[testVolume]
		env.Setup(EnvelopeSettings[testVolume, testVolume]{Envelope: envelope.Envelope[testVolume]{
			Enabled: true, Length: 20,
			Sustain: &loop.Normal{Settings: loop.Settings{Begin: 8, End: end}},
			Values:  []envelope.Point[testVolume]{{Pos: 0, Length: 8, Y: 0}, {Pos: 8, Length: 12, Y: 1}, {Pos: 20, Y: 0}},
		}})
		env.Attack()
		for tick := range 103 {
			want := tick
			if tick >= 8 {
				want = 8 + (tick-8)%max(1, end-8)
			}

			value := float64(want) / 8
			if want >= 8 {
				value = float64(20-want) / 12
			}

			if env.GetEnvelopePosition() != want || !almostEqualVol(env.GetCurrentValue().ToVolume(), testVolume(value).ToVolume(), 1e-6) || !env.IsKeyOn() {
				t.Fatalf("end %d tick %d: position %d value %v, want %d/%v",
					end,
					tick,
					env.GetEnvelopePosition(),
					env.GetCurrentValue(),
					want,
					value)
			}

			env.Advance()
		}

		pos := env.GetEnvelopePosition()
		env.Release()
		for pos < 20 {
			pos++
			env.Advance()
			if env.GetEnvelopePosition() != pos || env.IsDone() || !almostEqualVol(env.GetCurrentValue().ToVolume(), testVolume(float64(20-pos)/12).ToVolume(), 1e-6) {
				t.Fatalf("release end %d tick %d: position %d value %v",
					end,
					pos,
					env.GetEnvelopePosition(),
					env.GetCurrentValue())
			}
		}

		env.Advance()
		if !env.IsDone() || env.GetCurrentValue() != 0 {
			t.Fatal("did not hold last value")
		}
	}
}

func TestReplaceEnvelopeShorterSustain(t *testing.T) {
	data := envelope.Envelope[testVolume]{
		Enabled: true, Length: 16,
		Values: []envelope.Point[testVolume]{{Length: 16}, {Pos: 16, Y: 1}},
	}

	var env VolumeEnvelope[testVolume]
	env.Setup(EnvelopeSettings[testVolume, testVolume]{Envelope: data})
	env.Attack()
	for range 11 {
		env.Advance()
	}

	data.Sustain = &loop.Normal{Settings: loop.Settings{Begin: 4, End: 8}}
	env.ReplaceEnvelope(data)
	if env.GetEnvelopePosition() != 4 || env.GetCurrentValue() != 0.25 || !env.IsKeyOn() {
		t.Fatalf("carried cursor %d, value %v",
			env.GetEnvelopePosition(),
			env.GetCurrentValue())
	}
}

func TestEnvelopeSustainToLoop(t *testing.T) {
	for _, test := range []struct {
		begin, end int
		released   []int
	}{
		{7, 10, []int{6, 7, 8, 9, 7, 8, 9, 7}},
		{1, 4, []int{1, 2, 3, 1, 2, 3, 1, 2}},
	} {
		var env VolumeEnvelope[testVolume]
		env.Setup(EnvelopeSettings[testVolume, testVolume]{Envelope: envelope.Envelope[testVolume]{
			Enabled: true, Length: 12,
			Sustain: &loop.Normal{Settings: loop.Settings{Begin: 4, End: 7}},
			Loop:    &loop.Normal{Settings: loop.Settings{Begin: test.begin, End: test.end}},
			Values:  []envelope.Point[testVolume]{{Length: 12}, {Pos: 12, Y: 1}},
		}})
		env.Attack()
		for tick, want := range append([]int{1, 2, 3, 4, 5, 6, 4, 5, 6, 4, 5}, test.released...) {
			if tick == 11 {
				env.Release()
			}

			env.Advance()
			if env.WasKeyOn() != (tick < 11) || env.GetEnvelopePosition() != want || env.IsDone() || !almostEqualVol(env.GetCurrentValue().ToVolume(), testVolume(float64(want)/12).ToVolume(), 1e-6) {
				t.Fatalf("loop %d tick %d: position %d value %v key %v, want position %d",
					test.begin,
					tick,
					env.GetEnvelopePosition(),
					env.GetCurrentValue(),
					env.WasKeyOn(),
					want)
			}
		}
	}
}

func TestVolumeEnvelopeAdvancesAndFinishes(t *testing.T) {
	var env VolumeEnvelope[testVolume]
	finished := false
	onFinished := voice.Callback(func(v voice.Voice) { finished = true })

	env.Setup(EnvelopeSettings[testVolume, testVolume]{
		Envelope: envelope.Envelope[testVolume]{
			Enabled: true,
			Loop:    &loop.Disabled{},
			Sustain: &loop.Disabled{},
			Length:  12,
			Values: []envelope.Point[testVolume]{
				{Pos: 0, Length: 2, Y: testVolume(0)},
				{Pos: 10, Length: 0, Y: testVolume(1)},
			},
		},
		OnFinished: onFinished,
	})

	if v := env.GetCurrentValue(); !almostEqualVol(v.ToVolume(), 0, 1e-6) {
		t.Fatalf("initial envelope value mismatch: got %v", v)
	}

	if cb := env.Advance(); cb != nil {
		t.Fatalf("expected no callback on first advance")
	}
	if v := env.GetCurrentValue(); !almostEqualVol(v.ToVolume(), 0.5, 1e-6) {
		t.Fatalf("after first advance expected 0.5, got %v", v)
	}

	if cb := env.Advance(); cb != nil {
		t.Fatalf("expected no callback on second advance")
	}
	if v := env.GetCurrentValue(); !almostEqualVol(v.ToVolume(), 1, 1e-6) {
		t.Fatalf("after second advance expected 1.0, got %v", v)
	}

	var cb voice.Callback
	for i := 0; i < 16 && cb == nil; i++ {
		cb = env.Advance()
	}
	if cb == nil {
		t.Fatalf("expected callback when envelope finishes")
	}

	cb(nil)
	if !finished {
		t.Fatalf("expected returned callback to set finished flag")
	}
}

func TestEnvelopeHandlesNilLoopsDeterministically(t *testing.T) {
	var env VolumeEnvelope[testVolume]
	finished := false
	onFinished := voice.Callback(func(v voice.Voice) { finished = true })

	env.Setup(EnvelopeSettings[testVolume, testVolume]{
		Envelope: envelope.Envelope[testVolume]{
			Enabled: true,
			Length:  4,
			Values: []envelope.Point[testVolume]{
				{Pos: 0, Length: 2, Y: testVolume(0)},
				{Pos: 2, Length: 1, Y: testVolume(1)},
			},
		},
		OnFinished: onFinished,
	})

	if v := env.GetCurrentValue(); !almostEqualVol(v.ToVolume(), 0, 1e-6) {
		t.Fatalf("initial value mismatch: got %v", v)
	}

	_ = env.Advance()
	if v := env.GetCurrentValue(); v.ToVolume() <= 0 {
		t.Fatalf("expected progression after advance, got %v", v)
	}

	var cb voice.Callback
	for i := 0; i < 8 && cb == nil; i++ {
		cb = env.Advance()
	}
	if cb == nil {
		t.Fatalf("expected envelope to finish")
	}
	cb(nil)
	if !finished {
		t.Fatalf("expected finished callback to run")
	}
}
