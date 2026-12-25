package format

import (
	"bytes"
	"testing"

	"github.com/gotracker/playback/format/mod"
	"github.com/gotracker/playback/format/s3m/layout"
)

func TestMO3MODUnusedPattern(t *testing.T) {
	data := mo3TestMusic(mo3MOD, 4, 64, 0, 1, []byte{0}, []byte{0x12, 1, 48, 2, 0, 0})
	const header = len("MO3 test\x00\x00")
	data[header+5] = 2
	const assignments = header + mo3HeaderSize + 1
	tracks := bytes.Clone(data[assignments+8+2:])
	data = append(data[:assignments], make([]byte, 16)...)
	data[assignments+8] = 1
	data = append(data, 64, 0, 64, 0)
	data = append(data, tracks...)
	sample := mo3TestSample(16, 8, 0)
	sample[6], sample[7] = 128, 0
	data = append(data, sample...)
	loaded, err := readMO3(bytes.NewReader(mo3Fixture(5, data, make([]byte, 8))), nil)
	if err != nil {
		t.Fatal(err)
	}

	result := loaded.(*layout.Song)
	if result.NumChannels != 4 || len(result.Patterns) != 2 || !result.Amiga || !result.ChannelSettings[0].Memory.Shared.ProTracker {
		t.Fatalf("got %d channels, %d patterns, Amiga=%v, ProTracker=%v",
			result.NumChannels,
			len(result.Patterns),
			result.Amiga,
			result.ChannelSettings[0].Memory.Shared.ProTracker)
	}
}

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
