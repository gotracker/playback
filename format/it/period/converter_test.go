package period

import (
	"math"
	"testing"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	itNote "github.com/gotracker/playback/format/it/note"
	"github.com/gotracker/playback/format/it/system"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
)

func TestITHertzPitch(t *testing.T) {
	converter := HertzConverter{}
	for _, test := range []struct {
		key  note.Normal
		rate frequency.Frequency
		want period.Hertz
	}{
		{60, 0, 8363},
		{48, 8363, 4181},
		{60, 22050, 22050},
		{69, 22050, 37083},
		{81, 22050, 74167},
		{71, 24050, 45400},
	} {
		pitch := converter.GetPeriodAtRate(test.key, test.rate)
		if pitch != test.want || converter.GetSamplerAdd(pitch, test.rate, 48000) != float64(test.want)/48000 {
			t.Errorf("note %d C5Speed %v: got %d Hz, want %d",
				test.key,
				test.rate,
				pitch,
				test.want)
		}
	}

	if pitch, _ := converter.PortaUp(37083, 4); pitch != 37471 {
		t.Errorf("F01: %d Hz",
			pitch)
	}

	if pitch, _ := converter.PortaDown(37083, 4); pitch != 36702 {
		t.Errorf("E01: %d Hz",
			pitch)
	}

	if pitch, _ := converter.PortaToNote(37083, 1020, 44100); pitch != 44100 {
		t.Errorf("GFF: %d Hz",
			pitch)
	}

	if pitch, _ := converter.PortaUp(37083, 1020); pitch != 0 {
		t.Errorf("upward slide overflow: %d Hz",
			pitch)
	}
}

func TestLegacyAmigaPitch(t *testing.T) {
	for _, test := range []struct {
		key  note.Normal
		rate frequency.Frequency
		want period.Amiga
	}{
		{60, 0, 1712},
		{69, 22050, 385},
		{81, 22050, 192},
		{71, 8363, 907},
	} {
		pitch := TunedConverter.GetPeriodAtRate(test.key, test.rate)
		wantHz := float64(8363*1712*16/int(test.want)) / 16
		if pitch != test.want || TunedConverter.GetSamplerAdd(pitch, test.rate, 1) != wantHz {
			t.Errorf("note %d C5Speed %v: got period %d, want %d",
				test.key,
				test.rate,
				pitch,
				test.want)
		}
	}
}

func TestAmigaC5Speed(t *testing.T) {
	for _, rate := range []frequency.Frequency{8363, 22050} {
		for octave := 4; octave <= 6; octave++ {
			key := itNote.FromItNote(itfile.Note(octave * 12))
			pitch := AmigaConverter.GetPeriod(key)
			want := math.Ldexp(float64(rate), octave-5)
			if got := AmigaConverter.GetSamplerAdd(pitch, rate, 1); math.Abs(got-want) > 1e-8 {
				t.Errorf("C-%d C5Speed %v: period %d plays at %g Hz, want %g",
					octave,
					rate,
					pitch,
					got,
					want)
			}
		}
	}
}

func TestConvertersConfigured(t *testing.T) {
	amiga, ok := AmigaConverter.(period.AmigaConverter)
	if !ok {
		t.Fatalf("expected AmigaConverter to be period.AmigaConverter")
	}

	if amiga.MinPeriod != 1 || amiga.MaxPeriod != math.MaxUint16 {
		t.Fatalf("unexpected AmigaConverter bounds: min %d max %d",
			amiga.MinPeriod,
			amiga.MaxPeriod)
	}

	if amiga.System != system.ITSystem {
		t.Fatalf("unexpected AmigaConverter system")
	}

	linear, ok := LinearConverter.(period.LinearConverter)
	if !ok {
		t.Fatalf("expected LinearConverter to be period.LinearConverter")
	}

	if linear.System != system.ITSystem {
		t.Fatalf("unexpected LinearConverter system")
	}
}
