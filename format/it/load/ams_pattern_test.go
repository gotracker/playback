package load

import (
	"testing"

	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/period"
)

func TestAMSPackets(t *testing.T) {
	pattern, err := readAMSPattern([]byte{
		0, 0x80 | 48, 1, 0x8f, 135, 0x40,
		0x41, 0x11, 3, 0xc1, 0x0c, 127,
		0xff, 0xc0, 0x60, 0xc1, 0x0d, 0x27,
	}, 2, false)
	if err != nil {
		t.Fatal(err)
	}

	first := pattern[0].(layout.Row[period.Hertz])
	if cell := first[0]; !cell.HasNote() || cell.Note != 60 || cell.Instrument != 1 || !cell.HasVolume() || cell.VolPan != 0 || cell.Effect.ToRune() != 'T' || cell.EffectParameter != 135 {
		t.Fatalf("chained packet: %+v", cell)
	}

	if cell := first[1]; cell.HasNote() || cell.HasInstrument() || cell.VolPan != 64 || cell.Effect.ToRune() != 'F' || cell.EffectParameter != 0xe3 {
		t.Fatalf("separate packets: %+v", cell)
	}

	volume := pattern[2].(layout.Row[period.Hertz])[0]
	effect := pattern[3].(layout.Row[period.Hertz])[1]
	if pattern[1].(layout.Row[period.Hertz])[0].What != 0 || volume.HasCommand() || volume.VolPan != 32 || effect.HasVolume() || effect.EffectParameter != 27 {
		t.Fatal("row or column state leaked")
	}

	for _, data := range [][]byte{{0x80, 48}, {0xc0, 0x0c}, {0xc0, 0xc1}, {2, 48, 1}, {0, 48, 1}} {
		if _, err := readAMSPattern(data, 2, false); err == nil {
			t.Errorf("accepted invalid pattern %x", data)
		}
	}
}
