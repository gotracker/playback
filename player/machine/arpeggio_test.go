package machine

import (
	"math"
	"testing"

	itPeriod "github.com/gotracker/playback/format/it/period"
	modPeriod "github.com/gotracker/playback/format/s3m/period"
	xmPeriod "github.com/gotracker/playback/format/xm/period"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
)

func TestGlissandoPeriod(t *testing.T) {
	for _, rate := range []frequency.Frequency{8363, 22050} {
		it := itPeriod.HertzConverter{}
		root := it.GetPeriodAtRate(note.Normal(60), rate)
		next := it.GetPeriodAtRate(note.Normal(61), rate)
		if glissandoPeriod[period.Hertz](it, root, rate, 0) != root || glissandoPeriod[period.Hertz](it, root+1, rate, 0) != next {
			t.Fatalf("IT rate %v: want %d and %d",
				rate,
				root,
				next)
		}

		s3m := modPeriod.TunedConverter
		start := s3m.GetPeriodAtRate(note.Normal(48), rate)
		end := s3m.GetPeriodAtRate(note.Normal(49), rate)
		if glissandoPeriod[period.Amiga](s3m, start, rate, 0) != start || glissandoPeriod[period.Amiga](s3m, start-1, rate, 0) != end {
			t.Fatalf("S3M rate %v: want %d and %d",
				rate,
				start,
				end)
		}
	}

	for _, fine := range []note.Finetune{-32, 0, 48} {
		linear := xmPeriod.FT2[period.Linear]{PeriodConverter: xmPeriod.LinearConverter}
		amiga := xmPeriod.FT2[period.Amiga]{PeriodConverter: xmPeriod.AmigaConverter}
		mid := linear.GetPeriodWithFinetune(48, fine+64)
		midAmiga := amiga.GetPeriodWithFinetune(48, fine+64)
		for offset := range 2 {
			got := glissandoPeriod[period.Linear](linear, period.Linear{Finetune: mid.Finetune + note.Finetune(offset)}, 8363, fine)
			gotAmiga := glissandoPeriod[period.Amiga](amiga, midAmiga-period.Amiga(offset), 8363, fine)
			if got != linear.GetPeriodWithFinetune(48+offset, fine) || gotAmiga != amiga.GetPeriodWithFinetune(48+offset, fine) {
				t.Fatalf("XM fine %d offset %d: linear %v Amiga %d",
					fine,
					offset,
					got,
					gotAmiga)
			}
		}
	}
}

func TestMODArpeggioWrap(t *testing.T) {
	pc := modPeriod.MODAmigaConverter
	ops := arpeggiosFor[period.Amiga]()
	for _, test := range []struct {
		shift int8
		want  int
	}{{10, 71}, {11, 72}, {12, 36}} {
		base := pc.GetPeriod(note.Normal(60)) - 1
		got, ratio := ops.mod(pc, base, test.shift, true)
		plain, normalRatio := ops.mod(pc, base, test.shift, false)
		if plain != pc.GetPeriod(note.Normal(61+test.shift)) || normalRatio != 1 {
			t.Fatalf("non-PT %d: %d",
				test.shift,
				plain)
		}

		if test.want == 72 {
			if float64(got)/ratio != 4*65536 {
				t.Fatalf("Paula wrap %d / %g",
					got,
					ratio)
			}
		} else if got != pc.GetPeriod(note.Normal(test.want)) || ratio != 1 {
			t.Fatalf("shift %d got %d",
				test.shift,
				got)
		}
	}
}

func TestXMArpeggioPitch(t *testing.T) {
	linearOps := arpeggiosFor[period.Linear]()
	amigaOps := arpeggiosFor[period.Amiga]()
	for _, fine := range []int{-32, 32} {
		rate := frequency.Frequency(math.Floor(8363 * math.Exp2(float64(fine)/1536)))
		for _, slide := range []int{31, 32, 33} {
			base := period.Linear{Finetune: note.Finetune(48*64 + slide)}
			got, ratio := xmArpeggioPitch(linearOps, xmPeriod.LinearConverter, base, 3, 0, rate)
			key := 51
			if slide > 32 {
				key++
			}

			if int(got.Finetune) != key*64 || ratio != 1 {
				t.Fatalf("fine %d slide %d: %v",
					fine,
					slide,
					got)
			}

			if root, scale := xmArpeggioPitch(linearOps, xmPeriod.LinearConverter, base, 0, 0, rate); root != base || scale != 1 {
				t.Fatal("changed linear root")
			}
		}

		for _, test := range []struct{ base, want period.Amiga }{{1712, 1460}, {1640, 1378}} {
			got, ratio := xmArpeggioPitch(amigaOps, xmPeriod.AmigaConverter, test.base, 3, 0, rate)
			want := test.want
			if fine > 0 {
				if test.base == 1712 {
					want = 1418
				} else {
					want = 1340
				}
			}

			if got != want || math.Abs(float64(rate)*ratio-8363) > 1e-8 {
				t.Fatalf("fine %d base %d got %d want %d",
					fine,
					test.base,
					got,
					want)
			}
		}

		linear, ratio := xmArpeggioPitch(linearOps, xmPeriod.LinearConverter, period.Linear{Finetune: 95 * 64}, 7, 0, rate)
		amiga, scale := xmArpeggioPitch(amigaOps, xmPeriod.AmigaConverter, 113, 7, 0, rate)
		if linear.Finetune != 96*64 || amiga != 107 || ratio != scale || math.Abs(float64(rate)*scale-8363) > 1e-8 {
			t.Fatalf("ceiling %v %d (%g, %g)",
				linear,
				amiga,
				ratio,
				scale)
		}
	}
}

func TestITArpeggioPitch(t *testing.T) {
	hertzOps := arpeggiosFor[period.Hertz]()
	amigaOps := arpeggiosFor[period.Amiga]()
	linearOps := arpeggiosFor[period.Linear]()
	for _, test := range []struct {
		shift int8
		ratio int64
	}{
		{3, 77936},
		{7, 98193},
	} {
		hz, scale := hertzOps.it(itPeriod.HertzConverter{}, 74167, test.shift, 22050)
		if int64(hz) != (74167*test.ratio+32768)>>16 || scale != 1 {
			t.Fatalf("74167 Hz shifted by %d: %d Hz, scale %g",
				test.shift,
				hz,
				scale)
		}

		for _, input := range []period.Amiga{425, 428, 431} {
			got, scale := amigaOps.it(itPeriod.AmigaConverter, input, test.shift, 8363)
			want := (int64(input)*65536 + test.ratio/2) / test.ratio
			if int64(got) != want || scale != 1 {
				t.Fatalf("%d shifted by %d: %d want %d",
					input,
					test.shift,
					got,
					want)
			}
		}

		input := period.Linear{Finetune: 60*64 + 19}
		pc := itPeriod.LinearConverter
		got, scale := linearOps.it(pc, input, test.shift, 8363)
		base := int64(math.Round(8363 * math.Exp2(19.0/768)))
		want := (base*test.ratio + 32768) >> 16
		if got.Finetune%64 != 19 || math.Abs(float64(pc.GetFrequency(got)*8363)*scale-float64(want)) > 1e-8 {
			t.Fatalf("shift %d: %v scale %g want %d Hz",
				test.shift,
				got,
				scale,
				want)
		}
	}
}
