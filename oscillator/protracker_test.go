package oscillator

import (
	"testing"

	"github.com/gotracker/playback/voice/oscillator"
)

func TestGetProtrackerSineWrapsAndSigns(t *testing.T) {
	if v := GetProtrackerSine(0); v != 0 {
		t.Fatalf("expected sine at 0 to be 0, got %v", v)
	}

	posPos := GetProtrackerSine(8)
	posNeg := GetProtrackerSine(40)
	if posPos <= 0 {
		t.Fatalf("expected positive sine at pos 8, got %v", posPos)
	}
	if posNeg >= 0 {
		t.Fatalf("expected negative sine after wrap, got %v", posNeg)
	}
	if diff := posPos - (-posNeg); diff > 1e-4 {
		t.Fatalf("expected magnitudes to mirror within tolerance, diff=%v", diff)
	}
}

func TestProtrackerTables(t *testing.T) {
	for shape, expected := range [4][6]int{
		{0, 12, 12, 0, -12, 0},
		{0, -4, -124, 127, 3, 0},
		{127, 127, 127, -127, -127, 127},
		{98, -127, -76, -23, -95, 98},
	} {
		for _, hold := range []int{0, 4} {
			osc := NewProtrackerOscillator().(*protrackerOscillator)
			osc.SetWaveform(oscillator.WaveTableSelect(shape + hold))
			for step, phase := range []int{0, 1, 31, 32, 63, 64} {
				osc.Advance(phase - int(osc.Pos))
				if got := osc.GetWave(127); got != float32(expected[step]) || got != osc.GetWave(127) {
					t.Fatalf("shape %d phase %d: %v want %d",
						shape,
						phase,
						got,
						expected[step])
				}
			}

			osc.Advance(19)
			osc.Reset()
			if hold == 0 && osc.Pos != 0 || hold != 0 && osc.Pos != 19 {
				t.Fatalf("selector %v reset to %v",
					osc.Table,
					osc.Pos)
			}
		}
	}
}

func TestFT2Ramp(t *testing.T) {
	vibrato, tremolo := NewProtrackerOscillator(), NewProtrackerOscillator()
	ramp := tremolo.(*protrackerOscillator)
	for _, test := range []struct{ vib, trem, want int }{
		{31, 31, 124},
		{32, 31, 3},
		{31, 32, 0},
		{32, 32, -127},
		{31, 33, -4},
		{32, 33, -123},
	} {
		vibrato.HardReset()
		vibrato.Advance(test.vib)
		ramp.HardReset()
		ramp.Advance(test.trem)
		ramp.SetWaveform(WaveTableSelectSawtoothContinue)
		if got := ramp.FT2Ramp(127, vibrato); got != float32(test.want) || ramp.FT2Ramp(127, nil) != -ramp.GetWave(127) {
			t.Fatalf("%+v: got %v",
				test,
				got)
		}
	}
}

func TestProtrackerOscillatorAdvanceAndReset(t *testing.T) {
	osc := NewProtrackerOscillator().(*protrackerOscillator)
	osc.SetWaveform(WaveTableSelectSineRetrigger)

	osc.Pos = 60
	osc.Advance(5) // wraps past 63
	if osc.Pos != 1 {
		t.Fatalf("expected position to wrap to 1, got %d", osc.Pos)
	}

	osc.HardReset()
	if osc.Pos != 0 {
		t.Fatalf("expected hard reset to zero position, got %d", osc.Pos)
	}

	osc.Advance(16)
	wave := osc.GetWave(0.5)
	expected := GetProtrackerSine(16) * 0.5
	if wave != expected {
		t.Fatalf("unexpected wave output: got %v want %v", wave, expected)
	}
}
