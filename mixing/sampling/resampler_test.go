package sampling

import (
	"math"
	"testing"

	"github.com/gotracker/playback/mixing/volume"
)

func TestSincTables(t *testing.T) {
	fixed, adaptive := NewResampler(SINC8), OpenMPTResampler()
	if adaptive.Mode() != 3 || fixed.Mode() != 4 || *fixed.row(0, 0) != *fixed.row(0, 2*unit) {
		t.Fatal("mode or fixed selection")
	}

	for _, sign := range []Increment{-1, 1} {
		for step, band := range map[Increment]int{0x130000000: 0, 0x130000001: 1, 0x180000000: 1, 0x180000001: 2} {
			if adaptive.row(0, step*sign) != &adaptive.adaptive[band][0] {
				t.Fatalf("step %x",
					step*sign)
			}
		}
	}

	seen := map[coefficients]bool{}
	for window := Hann; window <= Kaiser4T; window++ {
		custom := NewSINC8(0.97, window)
		seen[*custom.row(1<<31, 0)] = true
		for index, row := range custom.fixed {
			sum := 0
			for tap, weight := range row {
				sum += int(weight)
				if custom.fixed[8192-index][7-tap] != weight {
					t.Fatalf("asymmetric %d %d",
						window,
						index)
				}
			}

			if sum < 32764 || sum > 32772 {
				t.Fatalf("phase %d sum %d",
					index,
					sum)
			}
		}
	}

	if len(seen) != 8 || *NewSINC8(0.77, Kaiser4T).row(0, 0) == *fixed.row(0, 0) || !seen[*fixed.row(1<<31, 0)] {
		t.Fatal("window or cutoff selection")
	}

	if fixed.row(0xfffbffff, 0) != &fixed.fixed[8191] || fixed.row(0xfffc0000, 0) != &fixed.fixed[8192] {
		t.Fatal("last phase rounding")
	}

	for band, want := range []int16{31785, 16384, 13926} {
		if adaptive.adaptive[band][0][3] != want {
			t.Fatal(adaptive.adaptive[band][0])
		}
	}
}

func TestSincFullCutoffImpulse(t *testing.T) {
	var taps [8]volume.Matrix
	taps[3] = volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{0.5, -0.5}}

	for window := Hann; window <= Kaiser4T; window++ {
		pair := NewSINC8(1, window).Filter(Pos{}, &taps)
		if math.Abs(float64(pair.Get(0))-0.5) > 1.0/32768 || pair.Get(1) != -pair.Get(0) {
			t.Fatalf("window %d: full-cutoff impulse = %v",
				window,
				pair)
		}
	}
}

func TestSincResponse(t *testing.T) {
	for _, mode := range []Mode{SINC8, SINC8LP} {
		resampler := NewResampler(mode)
		for _, frequency := range []float64{0, 0.04, 0.42} {
			var energy, unfiltered float64
			for frame := range 500 {
				var taps [8]volume.Matrix
				for index := range taps {
					value := volume.Volume(math.Cos(2*math.Pi*frequency*float64(2*frame+index-3)) * 0.5)
					taps[index] = volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{value, -value}}
				}

				pair := resampler.Filter(Pos{}.WithIncrement(2*unit), &taps)
				if pair.Get(0) != -pair.Get(1) {
					t.Fatal("stereo")
				}

				energy += float64(pair.Get(0)*pair.Get(0)) / 500
				unfiltered += float64(taps[3].Get(0)*taps[3].Get(0)) / 500
			}

			if frequency == 0.42 && mode == SINC8LP {
				if math.Abs(energy-3.71309369802475e-5) > 1e-12 || math.Abs(unfiltered-0.125) > 1e-7 {
					t.Fatalf("OpenMPT reference mismatch %g, integer linear/cubic %g",
						energy,
						unfiltered)
				}
			}

			t.Logf("mode %d frequency %g mean square %.9g",
				mode,
				frequency,
				energy)
			if frequency == 0 && math.Abs(energy-0.25) > 0.03 || frequency == 0.04 && math.Abs(energy-0.125) > 0.02 || frequency == 0.42 && (energy < 0.001) != (mode == SINC8LP) {
				t.Fatal(energy)
			}
		}
	}
}
