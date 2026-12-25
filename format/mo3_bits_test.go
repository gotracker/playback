package format

import (
	"bytes"
	"testing"
)

func TestMO3Unpack(t *testing.T) {
	packed := []byte{'A', 0xcc, 0, 0xc0, 'B', 42}
	src := bytes.NewReader(packed)
	data, err := mo3Unpack(src, 7)
	if err != nil || string(data) != "AAAAAAB" || src.Len() != 1 {
		t.Fatalf("music %q, remaining %d: %v",
			data,
			src.Len(),
			err)
	}

	for _, invalid := range [][]byte{nil, packed[:4], {'A', 0x88}, {'A', 0xc8, 1}, {'A', 0xc7, 0, 0xff}} {
		if _, err := mo3Unpack(bytes.NewReader(invalid), 7); err == nil {
			t.Errorf("accepted %x", invalid)
		}
	}
}
