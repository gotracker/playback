package format

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/gotracker/playback/format/xm"
)

func TestMO3XM(t *testing.T) {
	music := mo3TestMusic(1, 1, 8, 1, 2, []byte{0x13, 1, 48, 2, 0, 15, 48, 0x11, 0x14, 2, 0x11, 1, 255})
	inst := make([]byte, 826)
	inst[6+48*4] = 1
	inst[484], inst[485], inst[492], inst[494], inst[496] = 1, 2, 64, 6, 32
	music = append(music, 0, 0)
	music = append(music, inst...)
	for range 2 {
		sample := mo3TestSample(0x10, 4, 0)
		binary.LittleEndian.PutUint32(sample[6:], 128)
		music = append(music, sample...)
	}

	packed := mo3Fixture(5, music, []byte{0, 0, 0, 0, 32, 64, 32, 0})
	plain := make([]byte, 336)
	copy(plain, "Extended Module: ")
	plain[37], plain[58], plain[59], plain[60], plain[61] = 26, 4, 1, 20, 1
	plain[64], plain[68], plain[70], plain[72], plain[74], plain[76], plain[78] = 1, 1, 1, 1, 1, 3, 125
	plain = append(plain, 9, 0, 0, 0, 0, 8, 0, 13, 0, 0x87, 49, 1, 0x40, 0x84, 0x62, 0x81, 97, 128, 128, 128, 128, 128)
	header := make([]byte, 263+40)
	header[0], header[1], header[27], header[29] = 7, 1, 1, 40
	header[131], header[133], header[135], header[225], header[233] = 64, 6, 32, 2, 1
	header[263], header[271], header[275], header[277], header[278] = 4, 4, 64, 1, 128
	plain = append(plain, header...)
	plain = append(plain, 32, 32, 224, 224)
	control, err := xm.XM.LoadFromReader(bytes.NewReader(plain), nil)
	if err != nil {
		t.Fatal(err)
	}

	mo3Compare(t, packed, control)
}

func TestMO3MTM(t *testing.T) {
	music := mo3TestMusic(8, 1, 8, 0, 1, []byte{0x12, 1, 47, 2, 0, 0x11, 0x0f, 32})
	music[10+86] = 48
	sample := mo3TestSample(0x411, 4, 0)
	clear(sample[6:10])
	music = append(music, sample...)
	packed := mo3Fixture(5, music, []byte{0, 32, 0, 64, 0, 32, 0, 0, 0, 224, 0, 192, 0, 224, 0, 0})

	plain := make([]byte, 336)
	copy(plain, "Extended Module: ")
	plain[37], plain[58], plain[59], plain[60], plain[61] = 26, 4, 1, 20, 1
	plain[64], plain[68], plain[70], plain[72], plain[76], plain[78] = 1, 1, 1, 1, 3, 125
	plain = append(plain, 9, 0, 0, 0, 0, 8, 0, 12, 0, 0x83, 49, 1, 0x98, 12, 32, 128, 128, 128, 128, 128, 128)
	header := make([]byte, 263+40)
	header[0], header[1], header[27], header[29] = 7, 1, 1, 40
	header[263], header[271], header[275], header[277], header[278] = 16, 16, 64, 0x31, 48
	plain = append(plain, header...)
	plain = append(plain, 0, 32, 0, 32, 0, 224, 0, 224, 0, 224, 0, 224, 0, 32, 0, 32)
	control, err := xm.XM.LoadFromReader(bytes.NewReader(plain), nil)
	if err != nil {
		t.Fatal(err)
	}

	mo3Compare(t, packed, control)
}
