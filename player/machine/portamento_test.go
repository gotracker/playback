package machine

import (
	"testing"

	itPeriod "github.com/gotracker/playback/format/it/period"
	xmPeriod "github.com/gotracker/playback/format/xm/period"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
)

func TestPortaDirection(t *testing.T) {
	checkPortaDirection[period.Linear](t, xmPeriod.LinearConverter, period.Linear{Finetune: 3072})
	checkPortaDirection[period.Amiga](t, xmPeriod.AmigaConverter, 1712)
}

func checkPortaDirection[Pitch period.Period](t *testing.T, pc period.PeriodConverter[Pitch], dest Pitch) {
	for _, mode := range []PatternLoopMode{LoopIT, LoopMOD, LoopFT2} {
		for _, offset := range []period.Delta{-12, 12} {
			target, flag := dest, false
			initial, _ := pc.AddDelta(dest, offset)
			got, err := slidePorta(pc, mode, initial, &target, &flag, 16, false)
			if err != nil || any(got) != any(dest) || target.IsInvalid() != (mode != LoopFT2) || flag != (mode == LoopFT2 && offset < 0) {
				t.Fatalf("mode %v start %v got %v target %v flag %t",
					mode,
					initial,
					got,
					target,
					flag)
			}

			for _, bend := range []period.Delta{-8, 8} {
				bent, _ := pc.AddDelta(dest, bend)
				got, err = slidePorta(pc, mode, bent, &target, &flag, 2, false)
				want := bent
				if mode == LoopFT2 {
					want, _ = pc.PortaToNote(bent, 2, dest)
					if offset < 0 && bend < 0 {
						want = dest
					}
				}

				if err != nil || any(got) != any(want) {
					t.Fatalf("mode %v bend %v got %v want %v",
						mode,
						bend,
						got,
						want)
				}
			}
		}
	}
}

func TestITZeroSpeedPorta(t *testing.T) {
	for _, test := range []struct{ current, target, linear, amiga int }{
		{480, 500, 500, 500},
		{520, 500, 519, 520},
		{500, 0, 500, 500},
	} {
		for _, combined := range []bool{false, true} {
			flag := false
			linear, target := period.Linear{}, period.Linear{}
			linear.Finetune, target.Finetune = note.Finetune(test.current), note.Finetune(test.target)
			got, err := slidePorta[period.Linear](itPeriod.LinearConverter, LoopIT, linear, &target, &flag, 0, combined)
			dest := period.Amiga(test.target)
			amiga, err2 := slidePorta[period.Amiga](itPeriod.AmigaConverter, LoopIT, period.Amiga(test.current), &dest, &flag, 0, combined)
			hertzTarget := period.Hertz(test.target)
			hertz, hertzErr := slidePorta[period.Hertz](itPeriod.HertzConverter{}, LoopIT, period.Hertz(test.current), &hertzTarget, &flag, 0, combined)
			wantLinear, wantAmiga := test.current, test.current
			if combined {
				wantLinear, wantAmiga = test.linear, test.amiga
			}

			if hertzErr != nil || int(hertz) != wantAmiga {
				t.Fatalf("%+v combined %t got %d Hz, want %d: %v",
					test,
					combined,
					hertz,
					wantAmiga,
					hertzErr)
			}

			if err != nil || err2 != nil || int(got.Finetune) != wantLinear || int(amiga) != wantAmiga {
				t.Fatalf("%+v combined %t got %v %d",
					test,
					combined,
					got,
					amiga)
			}
		}
	}
}
