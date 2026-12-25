package load

import (
	"bytes"
	"testing"
)

func TestAMSUnpack(t *testing.T) {
	for _, test := range []struct {
		packed, want []byte
	}{
		{[]byte{0x66, 0, 0x66, 6, 0, 0x99}, []byte{255, 0, 128, 128, 127, 128, 0, 0}},
		{[]byte{0xac, 0x13, 0x80}, []byte{24, 206, 14}},
	} {
		got := make([]byte, len(test.want))
		if err := unpackAMS(test.packed, 0x66, got); err != nil || !bytes.Equal(got, test.want) {
			t.Errorf("unpack %x: got %x, %v; want %x",
				test.packed,
				got,
				err,
				test.want)
		}
	}

	for _, packed := range [][]byte{{0x66}, {0x66, 2}, {0x66, 4, 1}, {1, 2}, {1, 2, 3, 4}} {
		if err := unpackAMS(packed, 0x66, make([]byte, 3)); err == nil {
			t.Errorf("accepted malformed run %x", packed)
		}
	}
}
