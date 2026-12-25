package load

import (
	"bytes"
	"testing"
)

func TestMEDTempo(t *testing.T) {
	for _, test := range []struct {
		tempo  int
		flags  byte
		flags2 byte
		want   int
	}{
		{33, 0, 0, 125},
		{6, 0, 0, 122},
		{1, 0, 0, 734},
		{6, 0, 0x80, 158},
		{8, 0, 0x80, 30},
		{6, 0, 0x23, 112},
		{100, 0, 0x25, 150},
		{1, 0x40, 0x23, 179},
		{6, 0x40, 0, 123},
		{33, 0x40, 0, 99},
	} {
		if got := medBPM(test.tempo, test.flags, test.flags2); got != test.want {
			t.Errorf("medBPM(%d, %02x, %02x) = %d, want %d",
				test.tempo,
				test.flags,
				test.flags2,
				got,
				test.want)
		}
	}
}

func TestMEDTempoPlayback(t *testing.T) {
	for _, test := range []struct {
		tempo  int
		flags  byte
		flags2 byte
		frames int
	}{
		{6, 0, 0, 981},
		{6, 0x40, 0x23, 975},
		{6, 0, 0x23, 1076},
		{6, 0, 0x80, 760},
		{100, 0, 0x25, 800},
		{132, 0, 0, 240},
	} {
		data := medTestBank(medTestNotes(2), 0, bytes.Repeat([]byte{64}, 16))
		medTestWord(data, 556+260, test.tempo)
		data[556+263], data[556+264] = test.flags, test.flags2
		loaded, err := MED(bytes.NewReader(data), nil)
		if err != nil {
			t.Fatal(err)
		}

		frames := medRender(t, loaded, 1)[0]
		if len(frames) != test.frames || frames[len(frames)-1][0] <= 0 {
			t.Errorf("timing %+v: silent or got %d frames",
				test,
				len(frames))
		}
	}
}
