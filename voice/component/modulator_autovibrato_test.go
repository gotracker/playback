package component

import (
	"math"
	"testing"

	itOscillator "github.com/gotracker/playback/format/it/oscillator"
	itPeriod "github.com/gotracker/playback/format/it/period"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/voice/autovibrato"
)

func autoFixture(mode autovibrato.Mode, shape uint8, rate, depth, sweep int) AutoVibratoModulator[period.Linear] {
	var current AutoVibratoModulator[period.Linear]
	current.Setup(autovibrato.AutoVibratoSettings[period.Linear]{
		AutoVibratoConfig: autovibrato.AutoVibratoConfig[period.Linear]{PC: itPeriod.LinearConverter, Enabled: true, WaveformSelection: shape, Rate: rate, Depth: float32(depth), Sweep: sweep},
		Mode:              mode, Factory: itOscillator.OscillatorFactory,
	})
	return current
}

func TestITAutoSlidePrecision(t *testing.T) {
	for delta := -1025; delta <= 1025; delta++ {
		coarse := int64(math.Round(65536 * math.Exp2(float64(delta/4)/192)))
		fine := int64(math.Round(65536 * math.Exp2(float64(delta%4)/768)))
		for _, base := range []int64{256, 65536, 1712 << 8, 8363 << 8, math.MaxInt32} {
			want := (base * coarse >> 16) + (base * fine >> 16) - base
			if got := itAutoSlide(base, delta); got != want {
				t.Fatalf("base %d delta %d: %d, want %d",
					base,
					delta,
					got,
					want)
			}
		}
	}
}

func BenchmarkITAutoSlide(b *testing.B) {
	b.ReportAllocs()
	delta := -127
	for b.Loop() {
		itAutoSlide(8363<<8, delta)
		delta++
		if delta > 127 {
			delta = -127
		}
	}
}

func TestITAutoVibratoWaves(t *testing.T) {
	for _, test := range []struct {
		shape  uint8
		values [5]int
	}{
		{0, [5]int{0, 64, 0, -64, 0}},
		{1, [5]int{64, 32, 0, -32, 64}},
		{2, [5]int{64, 64, 0, 0, 64}},
		{8, [5]int{-64, -32, 0, 32, -64}},
	} {
		current := autoFixture(autovibrato.ImpulseTracker, test.shape, 64, 16, 173)
		for tick, want := range test.values {
			if current.keyed.wave != want {
				t.Fatalf("shape %d tick %d: %d want %d",
					test.shape,
					tick,
					current.keyed.wave,
					want)
			}

			current.Advance()
		}
	}

	current := autoFixture(autovibrato.ImpulseTracker, 3, 64, 16, 173)
	clone := current.Clone()
	var seen [128]bool
	for range 128 {
		if current.keyed.wave != clone.keyed.wave {
			t.Fatal("clone lost random phase")
		}

		seen[current.keyed.wave+64] = true
		current.Advance()
		clone.Advance()
	}

	distinct := 0
	for _, hit := range seen {
		if hit {
			distinct++
		}
	}

	if distinct < 3 {
		t.Fatalf("random sample oscillator held values for speed intervals: %d draws",
			distinct)
	}
}

func TestITAmigaVibratoBounds(t *testing.T) {
	for _, test := range []struct {
		pc    period.PeriodConverter[period.Amiga]
		base  period.Amiga
		limit int64
	}{
		{itPeriod.AmigaConverter, math.MaxUint16, math.MaxUint16},
		{itPeriod.LegacyLinearConverter{}, 80000, math.MaxInt32},
		{itPeriod.LegacyLinearConverter{}, math.MaxInt32, math.MaxInt32},
	} {
		var current AutoVibratoModulator[period.Amiga]
		current.settings.PC = test.pc
		current.keyed.wave, current.keyed.depth = -64, 4*256
		got, ratio, err := amigaVibrato(&current, test.base)
		fixed := min(itAutoSlide(int64(test.base)<<8, 4), test.limit<<8)
		if err != nil || got != period.Amiga(fixed>>8) || ratio != float64(fixed&^255)/float64(fixed) {
			t.Errorf("%T vibrato on %d: got %d, ratio %g, want fixed %d: %v",
				test.pc,
				test.base,
				got,
				ratio,
				fixed,
				err)
		}
	}
}

func TestModPlugAutoVibrato(t *testing.T) {
	var current AutoVibratoModulator[period.Amiga]
	current.Setup(autovibrato.AutoVibratoSettings[period.Amiga]{
		AutoVibratoConfig: autovibrato.AutoVibratoConfig[period.Amiga]{
			PC:      itPeriod.LegacyLinearConverter{ModPlug: true},
			Enabled: true,
			Rate:    64,
			Depth:   4,
			Sweep:   128,
		},
		Mode: autovibrato.ModPlug, SampleRate: 35000,
	})
	for tick, scale := range []int64{65595, 65536, 65359, 65536, 65773, 65536, 65300} {
		base, ratio, err := current.AdjustITPitch(1712)
		fixed := 1712 * scale / 256
		want := float64(35000*1712*16*256/fixed) / (35000 * 16)
		if err != nil || base != 1712 || ratio != want || current.keyed.depth != min(tick+1, 4)*256 {
			t.Fatalf("tick %d: pitch %d ratio %g, want %g, err %v",
				tick,
				base,
				ratio,
				want,
				err)
		}

		current.Advance()
	}
}

func TestITAutoVibratoSweep(t *testing.T) {
	base := period.Linear{Finetune: 4096}
	for _, test := range []struct{ rate, sweep int }{{1, 53}, {1, 0}, {0, 53}} {
		current := autoFixture(autovibrato.ImpulseTracker, 2, test.rate, 0x87, test.sweep)
		for tick := range 64 {
			want := min((tick+1)*test.sweep, 7*256) * test.rate
			for range 2 {
				got, err := current.GetAdjustedPeriod(base)
				if err != nil || current.keyed.depth != want || int(got.Finetune) != 4096+want/256 {
					t.Fatalf("%+v tick %d: %+v depth %d want %d (%v)",
						test,
						tick,
						got,
						current.keyed.depth,
						want,
						err)
				}
			}

			current.Advance()
		}
	}
}

func TestFT2AutoVibrato(t *testing.T) {
	for _, test := range []struct {
		shape uint8
		rate  int
		want  []int
	}{
		{0, 64, []int{-64, 0, 64, 0, -64}},
		{2, 64, []int{-64, 64, 64, -64, -64}},
		{1, 64, []int{-32, -64, 32, 0, -32}},
		{8, 64, []int{32, -64, -32, 0, 32}},
		{3, 0, []int{98, -127, -43, 88}},
		{2, 0, []int{-64, -64}},
	} {
		current := autoFixture(autovibrato.FastTracker2, test.shape, test.rate, 8, 0)
		for tick, wave := range test.want {
			got, err := current.GetAdjustedPeriod(period.Linear{Finetune: 4096})
			if err != nil || current.keyed.wave != wave || int(got.Finetune) != 4096-wave*8/64 {
				t.Fatalf("shape %d tick %d: wave %d period %v want wave %d",
					test.shape,
					tick,
					current.keyed.wave,
					got,
					wave)
			}

			current.Advance()
		}
	}
}

func TestFT2AutoVibratoRelease(t *testing.T) {
	for _, sweep := range []int{0, 3, 4} {
		for _, age := range []int{1, 3, 4, 5} {
			current := autoFixture(autovibrato.FastTracker2, 2, 0, 16, sweep)
			for range age {
				current.Advance()
			}

			current.Release()
			want := 4096
			if sweep != 0 && age*(4096/sweep) <= 4096 {
				want = 4096 / sweep
			}

			for range 4 {
				if got := min(4096, current.keyed.depth); got != want {
					t.Fatalf("sweep %d age %d: %d want %d",
						sweep,
						age,
						got,
						want)
				}

				current.Advance()
			}
		}
	}
}
