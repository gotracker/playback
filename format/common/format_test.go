package common

import (
	"strings"
	"testing"

	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/player/machine/settings"
	optional "github.com/heucuva/optional"
)

func TestVorbisCodebookLimits(t *testing.T) {
	const (
		orderedPair = 0x81
		ordered     = 0x01
	)

	for _, test := range []struct {
		name       string
		dimensions int
		entries    int
		lengths    byte
		valid      bool
	}{
		{"complete ordered pair", 1, 2, orderedPair, true},
		{"incomplete ordered pair", 1, 2, ordered, false},
		{"empty dimensions", 0, 2, orderedPair, false},
		{"excess dimensions", 257, 2, orderedPair, false},
		{"empty book", 1, 0, ordered, false},
		{"entry budget", 1, 1<<21 + 1, ordered, false},
	} {
		setup := []byte{0, 'B', 'C', 'V', byte(test.dimensions), byte(test.dimensions >> 8),
			byte(test.entries), byte(test.entries >> 8), byte(test.entries >> 16), test.lengths, 0}
		if got := validVorbisCodebooks(&vorbisBits{data: setup}, &[256]bool{}); got != test.valid {
			t.Errorf("%s: valid=%t, want %t",
				test.name,
				got,
				test.valid)
		}
	}
}

func TestVorbisSparseBookReferences(t *testing.T) {
	for _, test := range []struct {
		lengths byte
		usable  bool
	}{
		{0x02, false},
		{0x06, true},
	} {
		var books [256]bool
		setup := []byte{0, 'B', 'C', 'V', 1, 0, 2, 0, 0, test.lengths, 0}
		if !validVorbisCodebooks(&vorbisBits{data: setup}, &books) || books[0] != test.usable {
			t.Fatalf("sparse lengths %02x: usable=%t", test.lengths, books[0])
		}

		floor := []byte{1, 0, 1, 1 << 4, 0, 0, 0, 0, 0}
		if validVorbisFloor(&vorbisBits{data: floor}, &books) != test.usable {
			t.Errorf("floor masterbook accepted incorrectly for lengths %02x", test.lengths)
		}

		if validVorbisResidue(&vorbisBits{data: make([]byte, 16)}, &books) != test.usable {
			t.Errorf("residue classbook accepted incorrectly for lengths %02x", test.lengths)
		}
	}
}

func TestOpenMPTResampling(t *testing.T) {
	for _, field := range []string{
		"...R\x02\x00\x00\x00\x04\x00\x05\x00\x00\x01",
		"...R\x04\x00\x00\x00\x00\x00\x04\x00\x00\x00\x05\x00\x00\x00\x00\x00\x01\x00",
	} {
		var props OpenMPTProperties
		props.Read(strings.NewReader("XTPM..RV\x01\x00abcd"+field+"STPMVWSL\x04\x00abcdRSMP\x04\x00\x03\x00\x00\x00"), 4)
		modes := props.InstrumentResamplers
		if len(modes) != 4 || modes[0].Mode() != sampling.Nearest || modes[1].Mode() != sampling.SINC8 || modes[2] != nil || modes[3] != nil || props.SongResampler.Mode() != sampling.SINC8LP {
			t.Fatalf("instrument and song overrides: %+v",
				props)
		}
	}

	for _, invalid := range []string{"STPMRSMP\x04\x00\x00\x01\x00\x00", "STPMRSMP\x02\x00\x05\x00", "XTPM...R\x02\x00\x01\x00", "XTPM...R\xff\xffSTPMRSMP\x01\x00\x00"} {
		var props OpenMPTProperties
		props.Read(strings.NewReader(invalid), 2)
		if props.SongResampler != nil || props.InstrumentResamplers != nil {
			t.Fatalf("unexpected override for %q",
				invalid)
		}
	}
}

func TestOpenMPTMixLevels(t *testing.T) {
	var props OpenMPTProperties
	props.Read(strings.NewReader("STPM.MMP\x04\x00\x00\x00\x00\x00.APS\x04\x00\x2c\x01\x00\x00"), 0)
	if levels, ok := props.MixLevels.Get(); !ok || levels != 0 {
		t.Fatalf("original mix levels: %d, set %v",
			levels,
			ok)
	}

	if preamp, ok := props.SamplePreAmp.Get(); !ok || preamp != 300 {
		t.Fatalf("extended sample preamp: %d, set %v",
			preamp,
			ok)
	}

	var silent OpenMPTProperties
	silent.Read(strings.NewReader("STPM.APS\x02\x00\x00\x00.MMP\x04\x00\x04"), 0)
	if preamp, ok := silent.SamplePreAmp.Get(); !ok || preamp != 0 {
		t.Fatalf("muted sample preamp: %d, set %v",
			preamp,
			ok)
	}

	if _, ok := silent.MixLevels.Get(); ok {
		t.Fatal("accepted truncated mix levels")
	}
}

func TestConvertFeaturesToSettings(t *testing.T) {
	us := settings.UserSettings{}

	features := []feature.Feature{
		feature.SongLoop{Count: 2},
		feature.StartOrderAndRow{},
		feature.PlayUntilOrderAndRow{Order: 3, Row: 5},
		feature.SetDefaultTempo{Tempo: 6},
		feature.SetDefaultBPM{BPM: 7},
		feature.IgnoreUnknownEffect{Enabled: true},
	}

	if err := (Format{}).ConvertFeaturesToSettings(&us, features); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if us.SongLoopCount != 2 {
		t.Fatalf("expected SongLoopCount=2, got %d", us.SongLoopCount)
	}
	if o, set := us.Start.Order.Get(); set {
		t.Fatalf("expected Start.Order to remain unset, got %v", o)
	}
	if r, set := us.Start.Row.Get(); set {
		t.Fatalf("expected Start.Row to remain unset, got %v", r)
	}
	if o, set := us.PlayUntil.Order.Get(); !set || o != 3 {
		t.Fatalf("expected PlayUntil.Order=3, got %v set=%v", o, set)
	}
	if r, set := us.PlayUntil.Row.Get(); !set || r != 5 {
		t.Fatalf("expected PlayUntil.Row=5, got %v set=%v", r, set)
	}
	if us.Start.Tempo != 6 {
		t.Fatalf("expected Start.Tempo=6, got %d", us.Start.Tempo)
	}
	if us.Start.BPM != 7 {
		t.Fatalf("expected Start.BPM=7, got %d", us.Start.BPM)
	}
	if !us.IgnoreUnknownEffect {
		t.Fatalf("expected IgnoreUnknownEffect=true")
	}
}

func TestConvertFeaturesSetsStartOrderAndRow(t *testing.T) {
	us := settings.UserSettings{}

	features := []feature.Feature{
		feature.StartOrderAndRow{
			Order: optional.NewValue(4),
			Row:   optional.NewValue(2),
		},
	}

	if err := (Format{}).ConvertFeaturesToSettings(&us, features); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if o, set := us.Start.Order.Get(); !set || o != 4 {
		t.Fatalf("expected Start.Order=4 set, got %v set=%v", o, set)
	}
	if r, set := us.Start.Row.Get(); !set || r != 2 {
		t.Fatalf("expected Start.Row=2 set, got %v set=%v", r, set)
	}
}

type unknownFeature struct{}

func TestConvertFeaturesIgnoresUnknown(t *testing.T) {
	us := settings.UserSettings{}
	us.SongLoopCount = 5

	features := []feature.Feature{unknownFeature{}}

	if err := (Format{}).ConvertFeaturesToSettings(&us, features); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if us.SongLoopCount != 5 {
		t.Fatalf("expected SongLoopCount to remain 5, got %d", us.SongLoopCount)
	}
}

func TestConvertFeaturesSetsQuirksMode(t *testing.T) {
	us := settings.UserSettings{}

	features := []feature.Feature{
		feature.QuirksMode{
			Profile:      optional.NewValue("ft2.09"),
			LinearSlides: optional.NewValue(true),
		},
	}

	if err := (Format{}).ConvertFeaturesToSettings(&us, features); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if prof, ok := us.Quirks.Profile.Get(); !ok || prof != "ft2.09" {
		t.Fatalf("expected quirks profile ft2.09 set, got %v set=%v", prof, ok)
	}
	if linear, ok := us.Quirks.LinearSlidesOverride.Get(); !ok || !linear {
		t.Fatalf("expected linear slides override set true, got %v set=%v", linear, ok)
	}
}

func TestConvertFeaturesLeavesDefaultsOnEmpty(t *testing.T) {
	us := settings.UserSettings{}
	us.SongLoopCount = 4
	us.Start.Tempo = 3
	us.Start.BPM = 2
	us.IgnoreUnknownEffect = true

	if err := (Format{}).ConvertFeaturesToSettings(&us, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if us.SongLoopCount != 4 {
		t.Fatalf("expected SongLoopCount to stay 4, got %d", us.SongLoopCount)
	}
	if us.Start.Tempo != 3 || us.Start.BPM != 2 {
		t.Fatalf("expected Start tempo/BPM unchanged, got tempo=%d bpm=%d", us.Start.Tempo, us.Start.BPM)
	}
	if o, set := us.Start.Order.Get(); set {
		t.Fatalf("expected Start.Order to remain unset, got %v", o)
	}
	if r, set := us.Start.Row.Get(); set {
		t.Fatalf("expected Start.Row to remain unset, got %v", r)
	}
	if !us.IgnoreUnknownEffect {
		t.Fatalf("expected IgnoreUnknownEffect to remain true")
	}
}
