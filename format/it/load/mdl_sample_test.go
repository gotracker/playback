package load

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestMDLPackedPCM(t *testing.T) {
	for _, test := range []struct {
		width int
		bits  uint64
		want  []byte
	}{
		{1, 14 | 7<<5 | 4<<10 | 9<<17, []byte{3, 1, 9, 240}},
		{2, 0x0eab | 0x0712<<13 | 0x04fe<<26 | 0x0980<<41, []byte{0xab, 3, 0x12, 1, 0xfe, 9, 0x80, 240}},
	} {
		block := binary.LittleEndian.AppendUint64(nil, test.bits)
		got, err := unpackMDL(block, 4, test.width)
		if err != nil || !bytes.Equal(got, test.want) {
			t.Fatalf("got %x (%v), want %x",
				got,
				err,
				test.want)
		}
	}

	for _, block := range [][]byte{nil, {0, 0, 0, 0}, {2, 2, 2, 2}} {
		if _, err := unpackMDL(block, 6, 1); err == nil {
			t.Fatalf("accepted truncated sample %x", block)
		}
	}
}
