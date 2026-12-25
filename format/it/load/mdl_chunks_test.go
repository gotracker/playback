package load

import (
	"strings"
	"testing"
)

func TestMDLDBMChunks(t *testing.T) {
	for _, test := range []struct {
		magic, header, unknown, chunk, id string
	}{
		{mdlMagic, "DMDL\x11", "XX\x01\x00\x00\x00!", "IN\x02\x00\x00\x00ok", "IN"},
		{dbmMagic, "DBM0\x03\x00\x00\x00", "XXXX\x00\x00\x00\x01!", "INFO\x00\x00\x00\x02ok", "INFO"},
	} {
		input := test.header + test.unknown + test.chunk
		version, chunks, err := readMDLDBMChunks(strings.NewReader(input), test.magic)
		if err != nil || version != test.header[4] || len(chunks) != 1 || string(chunks[test.id]) != "ok" {
			t.Fatalf("%s: incorrect chunk decoding: %v",
				test.magic,
				err)
		}

		for _, invalid := range []string{"?" + input[1:], input[:4] + "\xff" + input[5:], input[:len(input)-1], input + test.chunk, input + "?", input + test.id + "\xff\xff\xff\xff"} {
			if _, _, err := readMDLDBMChunks(strings.NewReader(invalid), test.magic); err == nil {
				t.Fatalf("accepted invalid input %q", invalid)
			}
		}
	}
}
