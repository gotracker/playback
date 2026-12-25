package format

import (
	"bytes"
	"testing"

	"github.com/gotracker/playback/format/mod"
)

func TestMO3MOD(t *testing.T) {
	music := mo3TestMusic(0x88, 4, 64, 0, 1, []byte{0x13, 1, 48, 2, 0, 0x12, 3, 0}, []byte{0}, []byte{0}, []byte{0})
	sample := mo3TestSample(16, 8, 0)[6:]
	sample[0], sample[1] = 128, 0
	music = append(music, "wave\x00"...)
	music = append(music, sample...)
	pcm := []byte{0, 32, 64, 32, 0, 224, 192, 224}
	packed := mo3Fixture(4, music, pcm)
	plain := make([]byte, 1084+1024)
	plain[43], plain[45], plain[49], plain[950] = 4, 64, 4, 1
	copy(plain[1080:], "M.K.")
	copy(plain[1084:], []byte{1, 0xac, 0x1f, 3})
	control, err := mod.MOD.LoadFromReader(bytes.NewReader(append(plain, pcm...)), nil)
	if err != nil {
		t.Fatal(err)
	}

	mo3Compare(t, packed, control)
}
