package load

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"testing"
)

func galaxyPack(t *testing.T, plain []byte, signature string) []byte {
	t.Helper()
	var packed bytes.Buffer
	stream := zlib.NewWriter(&packed)
	if _, err := stream.Write(plain); err != nil {
		t.Fatal(err)
	}

	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}

	return galaxyWrap(packed.Bytes(), len(plain), signature)
}

func galaxyWrap(packed []byte, size int, signature string) []byte {
	header := make([]byte, 24)
	copy(header, signature)
	binary.LittleEndian.PutUint32(header[8:], uint32(len(header)+len(packed)))
	binary.LittleEndian.PutUint32(header[12:], crc32.ChecksumIEEE(packed))
	binary.LittleEndian.PutUint32(header[16:], uint32(len(packed)))
	binary.LittleEndian.PutUint32(header[20:], uint32(size))
	return append(header, packed...)
}

func TestGalaxyJ2BWrapper(t *testing.T) {
	for _, signature := range []string{"MUSE\xde\xad\xbe\xaf", "MUSE\xde\xad\xba\xbe"} {
		plain := galaxyTestModule(signature == j2bAMSignature)
		wrapped := galaxyPack(t, plain, signature)
		decoded, err := unpackJ2B(bytes.NewReader(wrapped))
		if err != nil || !bytes.Equal(decoded, plain) {
			t.Fatalf("unpack %x: %d bytes, %v",
				signature,
				len(decoded),
				err)
		}

		packed := wrapped[24:]
		corrupt := bytes.Clone(packed)
		corrupt[len(corrupt)-1] ^= 1
		invalid := map[string][]byte{
			"short header":  wrapped[:23],
			"short payload": wrapped[:len(wrapped)-1],
			"extra byte":    append(bytes.Clone(wrapped), 0),
			"short zlib":    galaxyWrap(packed[:len(packed)-1], len(plain), signature),
			"zlib checksum": galaxyWrap(corrupt, len(plain), signature),
			"extra zlib":    galaxyWrap(append(bytes.Clone(packed), 0), len(plain), signature),
			"empty payload": galaxyWrap(nil, len(plain), signature),
			"overrun":       galaxyWrap(packed, len(plain)-1, signature),
			"underrun":      galaxyWrap(packed, len(plain)+1, signature),
			"expansion":     galaxyWrap(packed, len(packed)*1032+1, signature),
			"oversized":     galaxyWrap(packed, galaxySizeLimit+1, signature),
		}
		for name, offset := range map[string]int{"signature": 0, "variant": 4, "file length": 8, "CRC": 12, "packed length": 16} {
			invalid[name] = bytes.Clone(wrapped)
			invalid[name][offset] ^= 1
		}

		for name, data := range invalid {
			if _, err := J2B(bytes.NewReader(data), nil); err == nil {
				t.Errorf("accepted %s for %x",
					name,
					signature)
			}
		}
	}
}
