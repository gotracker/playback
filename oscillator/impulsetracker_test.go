package oscillator

import (
	"math/rand/v2"
	"testing"
)

func TestImpulseClocks(t *testing.T) {
	vibrato := NewImpulseVibrato().(*impulseOscillator)
	tremolo := newImpulseOscillator(4)
	pan := NewImpulsePanbrello().(*impulseOscillator)
	if vibrato.NextWave(4, 64) != 24 || tremolo.NextWave(4, 64) != 0 || pan.NextWave(4, 64) != 0 || tremolo.Pos != 16 || pan.Pos != 4 {
		t.Fatal("incorrect initial phase or increment")
	}

	for _, osc := range []*impulseOscillator{vibrato, tremolo, pan} {
		osc.SetWaveform(WaveTableSelectSquareRetrigger)
		for _, phase := range []int{0, 1, 127, 128, 129, 255, 256} {
			osc.Pos = uint8(phase)
			want := float32(0)
			if phase&128 == 0 {
				want = 64
			}

			if got := osc.GetWave(64); got != want {
				t.Fatalf("square phase %d: %v want %v",
					phase,
					got,
					want)
			}
		}
	}
}

func TestImpulseRandom(t *testing.T) {
	for _, osc := range []*impulseOscillator{NewImpulseVibrato().(*impulseOscillator), newImpulseOscillator(4)} {
		osc.SetWaveform(WaveTableSelectRandomRetrigger)
		osc.random = *rand.NewPCG(1, 2)
		other := osc.Clone().(*impulseOscillator)
		control := rand.NewPCG(1, 2)
		var seen [128]bool
		for tick := range 4096 {
			other.NextWave(7, 64)
			want := int(control.Uint64()>>57) - 64
			if got := osc.NextWave(4, 64); got != float32(want) {
				t.Fatalf("tick %d: got %v want %d",
					tick,
					got,
					want)
			}

			seen[want+64] = true
		}

		for index, hit := range seen {
			if !hit {
				t.Fatalf("missing signed draw %d", index-64)
			}
		}
	}
}

func TestImpulsePanbrelloHold(t *testing.T) {
	pan := NewImpulsePanbrello().(*impulseOscillator)
	pan.random = *rand.NewPCG(11, 12)
	pan.SetWaveform(WaveTableSelectRandomRetrigger)
	control := rand.NewPCG(11, 12)
	for group, speeds := range [][]int{{4, 4, 4, 4}, {4, 4, 4, 4}, {4, 4}, {2, 3, 3}, {0}, {0}, {1}} {
		want := int(control.Uint64()>>57) - 64
		for tick, speed := range speeds {
			if got := pan.NextWave(speed, 64); got != float32(want) {
				t.Fatalf("group %d tick %d: %v want %d",
					group,
					tick,
					got,
					want)
			}
		}
	}

	pan.SetWaveform(WaveTableSelectRandomRetrigger)
	if pan.Pos != 0 || pan.held != 0 {
		t.Fatal("S53 reselection retained previous hold")
	}
}
