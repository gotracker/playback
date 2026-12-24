package sampling

import "testing"

func TestIncrementPhase(t *testing.T) {
	var pos Pos
	var raw int64
	for _, part := range []struct {
		rate   int64
		frames int
	}{
		{44100, 60 * 48000},
		{8363, 531},
		{-22050, 107},
		{48000, 123},
	} {
		step := NewIncrement(float64(part.rate) / 48000)
		want := (part.rate << 32) / 48000
		if int64(step) != want {
			t.Fatalf("increment %d want %d",
				step,
				want)
		}

		for frame := range part.frames {
			pos.Advance(step)
			raw += want
			if pos.Pos != int(raw>>32) || pos.Phase() != uint32(raw) || int(pos.Frac*1024) != int(uint32(raw)>>22) {
				t.Fatalf("rate %d at %d: position %v phase %08x want %d:%08x",
					part.rate,
					frame,
					pos,
					pos.Phase(),
					raw>>32,
					uint32(raw))
			}
		}
	}

	pos = Pos{Pos: 5}
	pos.SetPhase(0xffffffff)
	pos.Advance(1)
	if pos != (Pos{Pos: 6}) {
		t.Fatalf("exact frame crossing: %v",
			pos)
	}
}

func TestPingPongTurns(t *testing.T) {
	for _, test := range []struct {
		it   bool
		end  int
		step float32
		want []float32
	}{
		{true, 6, 1, []float32{2, 3, 4, 5, 4, 3, 2, 3, 4, 5, 4, 3, 2, 3}},
		{false, 6, 1, []float32{2, 3, 4, 5, 5, 4, 3, 2, 2, 3, 4, 5, 5, 4}},
		{true, 6, 3, []float32{2, 5, 2, 5, 2, 5}},
		{true, 6, 7, []float32{2, 3, 4, 5, 4, 3, 2, 3}},
		{false, 6, 17, []float32{2, 3, 4, 5, 5, 4, 3, 2, 2, 3}},
		{true, 5, 1, []float32{2, 3, 4, 3, 2, 2, 3, 4, 3, 2, 2}},
		{false, 4, 1, []float32{2, 3, 3, 2, 2, 3, 3, 2, 2}},
		{true, 6, 1.25, []float32{2, 3.25, 4.5, 5.75, 3, 2.25, 3.5, 4.75, 4, 2.75, 2.5}},
		{false, 6, 1.25, []float32{2, 3.25, 4.5, 5.75, 4, 2.75, 2, 2.75, 4, 5.25, 4.5, 3.25, 2}},
	} {
		pos := Pos{Pos: 2}
		for frame, want := range test.want {
			pos.SetPingPong(2, test.end, test.it)
			if float32(pos.Pos)+pos.Frac != want {
				t.Fatalf("IT %t end %d step %v frame %d: %v, want %v",
					test.it,
					test.end,
					test.step,
					frame,
					pos,
					want)
			}

			pos.Add(test.step)
		}
	}
}

func TestXMPingPongTurns(t *testing.T) {
	for _, step := range []float64{1, 1.25, 2.25, 3.75} {
		pos := Pos{Pos: 9}
		pos.SetPingPong(2, 10, false)
		pos.UseXMPingPong()
		pos.Advance(NewIncrement(step))
		if !pos.IsReverse() || float64(pos.Pos)+float64(pos.Frac) != 11-step {
			t.Fatalf("step %g: upper turn %+v",
				step,
				pos)
		}

		pos.Advance(NewIncrement(11 - step - 1.75))
		if pos.IsReverse() || pos.Pos != 2 || pos.Phase() != 1<<30 {
			t.Fatalf("step %g: lower turn %+v",
				step,
				pos)
		}
	}
}

func TestModPlugPingPongTurns(t *testing.T) {
	for _, test := range []struct {
		it   bool
		step float64
		want float32
	}{
		{false, 1, 9},
		{false, 1.25, 9.75},
		{true, 1.25, 8.75},
		{false, 2, 8},
		{false, 2.25, 9.75},
		{true, 3.75, 8.25},
	} {
		pos := Pos{Pos: 9}
		pos.SetPingPongMode(2, 10, test.it, true)
		pos.Advance(NewIncrement(test.step))
		if !pos.IsReverse() || float32(pos.Pos)+pos.Frac != test.want {
			t.Fatalf("%+v: upper turn %+v",
				test,
				pos)
		}

		pos.SetPingPongMode(2, 10, test.it, true)
		pos.Advance(NewIncrement(float64(test.want) - 1.75))
		if pos.IsReverse() || pos.Pos != 2 || pos.Phase() != 1<<30 {
			t.Fatalf("%+v: lower turn %+v",
				test,
				pos)
		}
	}
}

func TestPingPongOvershootPhase(t *testing.T) {
	pos := Pos{Pos: 2}
	pos.SetPingPong(2, 6, true)
	pos.Advance(NewIncrement(19) + 1)
	if pos.Pos != 3 || pos.Phase() != 1 || pos.reverse {
		t.Errorf("forward overshoot: %+v",
			pos)
	}

	pos.Advance(NewIncrement(15))
	if pos.Pos != 3 || pos.Phase() != 0xffffffff || !pos.reverse {
		t.Errorf("backward overshoot: %+v",
			pos)
	}

	pos.Advance(NewIncrement(14))
	if pos.Pos != 2 || pos.Phase() != 1 || pos.reverse {
		t.Errorf("low overshoot: %+v",
			pos)
	}

	pos = Pos{Pos: 2}
	pos.SetPingPong(2, 6, false)
	pos.Advance(NewIncrement(23) + 1)
	pos.Advance(NewIncrement(1))
	if pos.Pos != 2 || pos.Phase() != 1 || pos.reverse {
		t.Errorf("lost phase at repeated low endpoint: %+v",
			pos)
	}
}

func TestPosRepeatedReverse(t *testing.T) {
	pos := Pos{Pos: 2}
	pos.SetPingPong(2, 5, true)
	pos.Advance(NewIncrement(4.25))
	frame, phase := pos.InterpolationPosition()
	if !pos.IsReverse() || frame != 6 || phase != 0.25 {
		t.Fatal("expected repeated low endpoint", frame, phase)
	}

	before := pos
	pos.SetReverse(true)
	if pos != before {
		frame, phase = pos.InterpolationPosition()
		t.Fatal("repeating reverse changed the cursor", frame, phase)
	}

	pos.SetReverse(false)
	frame, phase = pos.InterpolationPosition()
	if pos.IsReverse() || frame != 7 || phase != 0.25 {
		t.Fatal("turning forward lost the held phase", frame, phase)
	}

	pos.Advance(NewIncrement(0.75))
	if pos.Pos != 3 || pos.Phase() != 0 {
		t.Fatal("incorrect advance after turning forward", pos)
	}
}

func TestPosReverseLoop(t *testing.T) {
	pos := Pos{Pos: 12, Frac: 0.25}
	pos.SetReverse(true)
	pos.SetReverseLoop(2, 7)
	if pos.Pos != 2 || pos.Frac != 0.25 {
		t.Fatal("unfolded position", pos)
	}

	pos.Advance(NewIncrement(10.5))
	if pos.Pos != 6 || pos.Frac != 0.75 || !pos.IsReverse() {
		t.Fatal("fractional reverse wrap", pos)
	}

	pos.SetReverse(false)
	pos.Advance(NewIncrement(0.5))
	if pos.Pos != 12 || pos.Frac != 0.25 || pos.IsReverse() {
		t.Fatal("forward cursor after reverse wrap", pos)
	}
}

func TestPosReverse(t *testing.T) {
	current := Pos{Pos: 4}
	for _, step := range []struct {
		amount float32
		want   Pos
	}{
		{-0.25, Pos{Pos: 3, Frac: 0.75}},
		{-4, Pos{Pos: -1, Frac: 0.75}},
		{0.25, Pos{}},
		{-1.125, Pos{Pos: -2, Frac: 0.875}},
		{5.125, Pos{Pos: 4}},
	} {
		current.Add(step.amount)
		if current != step.want {
			t.Fatalf("step %v: got %v want %v",
				step.amount,
				current,
				step.want)
		}
	}
}

func TestPosAddCarriesFraction(t *testing.T) {
	p := Pos{Pos: 1, Frac: 0.75}
	p.Add(0.5)
	if p.Pos != 2 {
		t.Fatalf("expected pos carry to 2, got %d",
			p.Pos)
	}

	if p.Frac < 0.24 || p.Frac > 0.26 {
		t.Fatalf("expected frac around 0.25, got %f",
			p.Frac)
	}
}
