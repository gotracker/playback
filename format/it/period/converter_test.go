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

func TestITLinearHertzSlides(t *testing.T) {
	converter := LinearHertzConverter{}
	if got := converter.GetPeriodAtRate(note.Normal(66), 13488); got != 19074 {
		t.Fatalf("F#5: got %d Hz, want 19074",
			got)
	}

	for _, test := range []struct {
		start period.Hertz
		delta period.Delta
		up    period.Hertz
		down  period.Hertz
	}{
		{0, 4, 0, 0},
		{1, 1, 2, 1},
		{19074, 0, 19074, 19074},
		{19074, 4, 19143, 19005},
		{13488, 768, 26976, 6744},
		{13488, 771, 26976, 6744},
	} {
		up, _ := converter.PortaUp(test.start, test.delta)
		down, _ := converter.PortaDown(test.start, test.delta)
		bend, _ := converter.AddDelta(test.start, -test.delta)
		if up != test.up || down != test.down || bend != down {
			t.Errorf("%+v: up %d, down %d, bend %d",
				test,
				up,
				down,
				bend)
		}
	}

	for _, target := range []period.Hertz{842, 844} {
		if got, err := converter.PortaToNote(843, 64, target); err != nil || got != target {
			t.Errorf("target %d Hz: got %d (%v)",
				target,
				got,
				err)
		}
	}
}

func TestLegacyLinearPitch(t *testing.T) {
	converter := LegacyLinearConverter{}
	for _, test := range []struct {
		key  note.Normal
		want period.Amiga
	}{
		{0, 54784},
		{48, 3424},
		{53, 2560},
		{60, 1712},
		{67, 1140},
		{77, 640},
		{91, 285},
		{95, 226},
		{119, 56},
	} {
		pitch := converter.GetPeriod(test.key)
		if pitch != test.want {
			t.Fatalf("note %d: period %d, want %d",
				test.key,
				pitch,
				test.want)
		}

		for _, rate := range []frequency.Frequency{8363, 44100, 44450} {
			want := float64(int(rate)*1712*16/int(test.want)) / 16 / 48000
			if got := converter.GetSamplerAdd(pitch, rate, 48000); got != want {
				t.Errorf("note %d C5Speed %v: step %g, want %g",
					test.key,
					rate,
					got,
					want)
			}
		}
	}

	if converter.GetSamplerAdd(0, 44100, 44100) != 0 || converter.GetSamplerAdd(1712, 0, 8363) != 1 {
		t.Fatal("unexpected silent or default-rate step")
	}
}

func TestLegacyLinearSlides(t *testing.T) {
	converter := LegacyLinearConverter{}
	for _, test := range []struct {
		start period.Amiga
		delta period.Delta
		up    period.Amiga
		down  period.Amiga
	}{
		{0, 4, 0, 0},
		{1712, 0, 1712, 1712},
		{285, 1, 284, 286},
		{1712, 4, 1706, 1718},
		{1712, 64, 1616, 1814},
		{1712, 67, 1616, 1814},
		{1712, 768, 856, 3424},
		{1, 1, 1, 2},
		{65535, 768, 32768, 131070},
		{math.MaxInt32, 768, 1 << 30, math.MaxInt32},
	} {
		up, _ := converter.PortaUp(test.start, test.delta)
		down, _ := converter.PortaDown(test.start, test.delta)
		bent, _ := converter.AddDelta(test.start, -test.delta)
		if up != test.up || down != test.down || bent != down {
			t.Errorf("period %d delta %d: up %d down %d bend %d, want %d/%d",
				test.start,
				test.delta,
				up,
				down,
				bent,
				test.up,
				test.down)
		}
	}

	for _, target := range []period.Amiga{1616, 1712, 1814} {
		if got, _ := converter.PortaToNote(1712, 768, target); got != target {
			t.Errorf("portamento overshot %d: got %d",
				target,
				got)
		}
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
