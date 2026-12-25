package load

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func symMODTestPack(length int, stream ...byte) []byte {
	header := binary.BigEndian.AppendUint32([]byte("PACK\xff\xff"), uint32(length))
	return append(header, stream...)
}

func TestSymMODPack(t *testing.T) {
	stream := symMODTestPack(25, 0, 2, 6, 7, 1, 3, 1, 2, 3, 4, 2, 5, 6, 7, 8, 3, 3, 255)
	want := []byte{6, 7, 1, 2, 3, 4, 1, 2, 3, 4, 1, 2, 3, 4, 5, 6, 7, 8, 5, 6, 7, 8, 0, 0, 0}
	data, err := unpackSymMOD(stream, 25)
	if err != nil || !bytes.Equal(data, want) {
		t.Fatalf("PACK decoded %v: %v",
			data,
			err)
	}

	for _, invalid := range [][]byte{
		stream[:9], stream[:len(stream)-2], symMODTestPack(1, 0, 1), symMODTestPack(1, 0, 2, 3, 4),
		symMODTestPack(4, 1, 2, 1, 2, 3, 4), symMODTestPack(8, 2, 1, 2, 3), symMODTestPack(2, 3, 4),
		symMODTestPack(1, 4, 1), symMODTestPack(10, 255), symMODTestPack(26, 3, 26), symMODTestPack(0xffffffff, 3, 2),
	} {
		if _, err := unpackSymMOD(invalid, 25); err == nil {
			t.Fatalf("accepted invalid PACK %x", invalid)
		}
	}
}

func TestSymMODDeltaBlocks(t *testing.T) {
	source := make([]byte, 8193)
	source[0], source[2048], source[4096], source[6144], source[8192] = 4, 254, 7, 3, 99
	symMODDelta16(source)
	if !bytes.Equal(source[:4096], bytes.Repeat([]byte{2, 4}, 2048)) || !bytes.Equal(source[4096:8192], bytes.Repeat([]byte{10, 7}, 2048)) || source[8192] != 99 {
		t.Fatal("incorrect delta plane order, block reset or partial tail")
	}
}
