package format

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/gotracker/playback/format/it"
)

func TestMO3IT(t *testing.T) {
	music := mo3TestMusic(0xf09, 1, 16, 1, 1, []byte{0x13, 1, 60, 2, 0, 15, 48, 0x11, 0x22, 2, 0x11, 1, 254})
	inst := make([]byte, 826)
	for key := range 120 {
		inst[4+4*key] = byte(key)
	}

	inst[4+4*60], inst[812], inst[813], inst[814] = 64, 128, 255, 255
	music = append(music, 0, 0)
	music = append(music, inst...)
	music = append(music, mo3TestSample(0x4010, 3, 2)...)
	packed := mo3Fixture(5, music, []byte{0x0c, 0xc0})

	plain := make([]byte, 288)
	copy(plain, "IMPM")
	plain[32], plain[36], plain[38], plain[44] = 1, 1, 1, 9
	copy(plain[40:], []byte{20, 2, 20, 2})
	copy(plain[48:], []byte{64, 62, 3, 125, 128})
	plain[64], plain[128], plain[193] = 32, 64, 208
	binary.LittleEndian.PutUint32(plain[197:], 288)
	header := plain[208:]
	copy(header, "IMPS")
	header[17], header[18], header[19], header[46], header[47] = 64, 17, 64, 1, 160
	header[48], header[56] = 3, 3
	binary.LittleEndian.PutUint32(header[60:], 8363)
	pattern := []byte{0x81, 7, 64, 1, 48, 0, 0x81, 8, 4, 2, 0, 0x81, 1, 254, 0}
	pattern = append(pattern, make([]byte, 13)...)
	binary.LittleEndian.PutUint32(header[72:], uint32(296+len(pattern)))
	plain = append(plain, byte(len(pattern)), 0, 16, 0, 0, 0, 0, 0)
	plain = append(plain, pattern...)
	plain = append(plain, 1, 3, 4)
	control, err := it.IT.LoadFromReader(bytes.NewReader(plain), nil)
	if err != nil {
		t.Fatal(err)
	}

	mo3Compare(t, packed, control)
}
