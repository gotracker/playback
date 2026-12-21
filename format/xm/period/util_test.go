package period

import (
	"testing"

	xmNote "github.com/gotracker/playback/format/xm/note"
	xmSystem "github.com/gotracker/playback/format/xm/system"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
)

func TestXMC4Pitch(t *testing.T) {
	key := xmNote.FromXmNote(49)
	pitch := AmigaConverter.GetPeriod(key)
	if rate := AmigaConverter.GetSamplerAdd(pitch, 8363, 1); pitch != 1712 || rate != 8363 {
		t.Errorf("C-4: period %d, rate %g Hz, want 1712 and 8363 Hz",
			pitch,
			rate)
	}

	if rate := CalcFinetuneC4SampleRate(8363, xmSystem.C4Note, 7); rate != 8363 {
		t.Errorf("C-4 finetune +7: got %v, want 8363 Hz",
			rate)
	}
}

func TestFT2Pitch(t *testing.T) {
	amiga := FT2[period.Amiga]{PeriodConverter: AmigaConverter}
	linear := FT2[period.Linear]{PeriodConverter: LinearConverter}
	for _, test := range []struct {
		key    int
		fine   note.Finetune
		period period.Amiga
	}{
		{0, 0, 27392},
		{48, -8, 1718},
		{48, -1, 1718},
		{48, 7, 1712},
		{48, 8, 1706},
		{48, 64, 1664},
		{59, 0, 906},
		{60, 0, 856},
	} {
		pitch := amiga.GetPeriodWithFinetune(test.key, test.fine)
		want := float64(8363*1712*16/int(test.period)) / 16
		if pitch != test.period || amiga.GetSamplerAdd(pitch, 8608, 1) != want {
			t.Errorf("key %d fine %d: period %d, want %d at %g Hz",
				test.key,
				test.fine,
				pitch,
				test.period,
				want)
		}
	}

	for _, test := range []struct {
		key  int
		fine note.Finetune
		hz   float64
	}{
		{0, 0, 522.6875},
		{48, 0, 8363},
		{48, 64, 8608},
		{60, 0, 16726},
	} {
		pitch := linear.GetPeriodWithFinetune(test.key, test.fine)
		if got := linear.GetSamplerAdd(pitch, 8608, 1); got != test.hz {
			t.Errorf("key %d fine %d: got %g Hz, want %g Hz",
				test.key,
				test.fine,
				got,
				test.hz)
		}
	}
}

func TestFT2Arpeggio(t *testing.T) {
	amiga := FT2[period.Amiga]{PeriodConverter: AmigaConverter}
	linear := FT2[period.Linear]{PeriodConverter: LinearConverter}
	for _, test := range []struct {
		amigaBase  period.Amiga
		linearBase note.Finetune
		fine       note.Finetune
		key        int
		wantFine   note.Finetune
	}{
		{1664, 60*64 + 32, 0, 51, 0},
		{1663, 60*64 + 33, 0, 52, 0},
		{131, 105*64 - 32, -64, 96, -64},
		{124, 105*64 + 32, 64, 96, 0},
	} {
		if got, want := amiga.Arpeggio(test.amigaBase, 3, test.fine), amiga.GetPeriodWithFinetune(test.key, test.wantFine); got != want {
			t.Errorf("Amiga %+v: got %d, want %d",
				test,
				got,
				want)
		}

		base := period.Linear{Finetune: test.linearBase}
		if got, want := linear.Arpeggio(base, 3, test.fine), linear.GetPeriodWithFinetune(test.key, test.wantFine); got != want {
			t.Errorf("linear %+v: got %v, want %v",
				test,
				got,
				want)
		}
	}
}

func TestCalcFinetuneC4SampleRateIdentity(t *testing.T) {
	got := CalcFinetuneC4SampleRate(xmSystem.DefaultC4SampleRate, note.Semitone(xmSystem.C4Note), 0)
	if got != xmSystem.DefaultC4SampleRate {
		t.Fatalf("expected unchanged c4 sample rate, got %v", got)
	}
}

func TestCalcFinetuneC4SampleRateAdjusts(t *testing.T) {
	got := CalcFinetuneC4SampleRate(xmSystem.DefaultC4SampleRate, note.Semitone(xmSystem.C4Note), note.Finetune(64))
	if got != 8608 {
		t.Fatalf("expected finetune to raise rate to 8608, got %v", got)
	}
}

func TestConvertersConfigured(t *testing.T) {
	linear, ok := LinearConverter.(period.LinearConverter)
	if !ok {
		t.Fatalf("expected LinearConverter to be period.LinearConverter")
	}
	amiga, ok := AmigaConverter.(period.AmigaConverter)
	if !ok {
		t.Fatalf("expected AmigaConverter to be period.AmigaConverter")
	}

	if linear.System != xmSystem.XMSystem {
		t.Fatalf("unexpected LinearConverter system")
	}
	if amiga.MaxPeriod != 31999 || amiga.MinPeriod != 1 {
		t.Fatalf("unexpected AmigaConverter bounds: min %d max %d", amiga.MinPeriod, amiga.MaxPeriod)
	}
	if amiga.System != xmSystem.XMSystem {
		t.Fatalf("unexpected AmigaConverter system")
	}
}
