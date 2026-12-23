package sampling

import (
	"math"
	"slices"
	"testing"

	"github.com/gotracker/playback/mixing/volume"
)

func TestPaulaTables(t *testing.T) {
	seen := map[blepTable]bool{}
	for _, model := range []PaulaModel{PaulaA500, PaulaA1200, PaulaUnfiltered} {
		for _, led := range []bool{false, true} {
			settings := PaulaSettings{Model: model, LED: led, Rate: 48000}
			table := *settings.table()
			if table[0] != 1<<17 || table[2047] != 0 || seen[table] != (model == PaulaUnfiltered && led) {
				t.Fatalf("model %d LED %t",
					model,
					led)
			}

			seen[table] = true
			var positive, negative Paula
			for frame := range 64 {
				read := func(int) volume.Matrix {
					return volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{0.75, 0.25}}
				}

				pos := positive.Sample(settings, Pos{}, 1, read)
				neg := negative.Sample(settings, Pos{}, 1, func(offset int) volume.Matrix { return read(offset).Apply(-1) })
				if pos != -neg || frame > 30 && (pos != 0.5 || positive.count != 0) {
					t.Fatal(model, led, frame, pos, neg)
				}
			}
		}
	}

	if len(seen) != 5 || (PaulaSettings{Model: PaulaAuto}).table() != (PaulaSettings{Model: PaulaA1200}).table() {
		t.Fatal("Paula model resolution")
	}
}

func TestPaulaSweep(t *testing.T) {
	const frames = 8192
	var source [frames + 1]volume.Volume
	phase := 0.0
	for index := range source {
		phase += 2 * math.Pi * (200 + 18000*float64(index)/frames) / 48000
		source[index] = volume.Volume(0.5 * math.Sin(phase))
	}

	var high [6]float64
	var unfiltered [frames]volume.Volume
	for index, model := range []struct {
		Model PaulaModel
		LED   bool
	}{
		{PaulaA500, false},
		{PaulaA500, true},
		{PaulaA1200, false},
		{PaulaA1200, true},
		{PaulaUnfiltered, false},
		{PaulaUnfiltered, true},
	} {
		settings := PaulaSettings{
			Rate:  48000,
			Model: model.Model,
			LED:   model.LED,
		}

		var state Paula
		var low float64
		for frame := range frames {
			value := state.Sample(settings, Pos{Pos: frame}.WithIncrement(unit), len(source), func(offset int) volume.Matrix {
				return volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{source[frame+offset]}}
			})
			if index == 4 {
				unfiltered[frame] = value
			} else if index == 5 && value != unfiltered[frame] {
				t.Fatalf("unfiltered LED changed sweep at %d",
					frame)
			}

			energy := float64(value) * float64(value)
			if frame >= 64 && frame < 384 {
				low += energy / 320
			} else if frame >= frames*3/4 {
				high[index] += energy / (frames / 4)
			}
		}

		if low < 0.10 || low > 0.14 {
			t.Fatalf("response %d low-band power %g",
				index,
				low)
		}
	}

	if !(0 < high[1] && high[1] < high[3] && high[3] < high[0] && high[0] < high[2] && high[2] < high[4]) {
		t.Fatalf("high-band power by model and LED: %v",
			high)
	}

	t.Logf("high-band power: %v",
		high)
}

func TestPaulaClock(t *testing.T) {
	for _, rate := range []int{44100, 48000, 96000} {
		settings := PaulaSettings{Model: PaulaA500, Rate: rate}
		render := func(block int) []volume.Volume {
			var state Paula
			var pos Pos
			var result []volume.Volume
			step := NewIncrement(1.3791)
			for start := 0; start < 1001; start += block {
				for range min(block, 1001-start) {
					result = append(result, state.Sample(settings, pos.WithIncrement(step), 0, func(offset int) volume.Matrix {
						return volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{volume.Volume((pos.Pos+offset)%2) - 0.5}}
					}))
					pos.Advance(step)
				}
			}

			if state.count < 2 || state.clock != uint32(math.Floor(1001.0*PaulaClockHz/float64(rate))) {
				t.Fatal(rate, state.count, state.clock)
			}

			state.Sample(PaulaSettings{Model: PaulaA500, Rate: rate + 1}, Pos{}.WithIncrement(5*unit), 1, func(offset int) volume.Matrix {
				if offset != 0 {
					t.Fatal("short sample read past end")
				}

				return volume.Matrix{Channels: 1}
			})
			if state.count != 0 || state.level != 0 {
				t.Fatal("rate reset")
			}

			return result
		}

		if !slices.Equal(render(1001), render(37)) {
			t.Fatal("uneven blocks")
		}
	}
}
