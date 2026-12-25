package load

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/voice/loop"
)

func plmTestPattern(rows, channels byte, cells ...byte) []byte {
	header := make([]byte, 32)
	binary.LittleEndian.PutUint32(header, uint32(len(header)+len(cells)))
	header[4], header[5] = rows, channels
	return append(header, cells...)
}

func TestPLMOverlappingTimeline(t *testing.T) {
	left := plmTestPattern(2, 1, 0x40, 1, 32, 0, 0, 0x41, 1, 0xff, 0, 0)
	right := plmTestPattern(2, 2, 0x51, 2, 64, 0, 0, 0x52, 2, 64, 0, 0, 0x53, 2, 64, 0, 0, 0x54, 2, 64, 0, 0)
	data := append(append([]byte{0}, left...), right...)
	pointers := binary.LittleEndian.AppendUint32([]byte{1, 0, 0, 0}, uint32(len(left)+1))
	placements := []byte{64, 0, 1, 1, 63, 0, 0, 0}
	patterns, err := plmTimeline(data, placements, pointers, 2, &[256]int{})
	if err != nil {
		t.Fatal(err)
	}

	if len(patterns) != 2 || len(patterns[0]) != 64 || len(patterns[1]) != 2 {
		t.Fatal("expected exactly 66 rows")
	}

	before := patterns[0][63].(layout.Row[period.Hertz])
	both := patterns[1][0].(layout.Row[period.Hertz])
	last := patterns[1][1].(layout.Row[period.Hertz])
	if before[0].Note != 60 || before[0].VolPan != 32 || both[0].Note != 61 || both[0].HasVolume() || both[1].Note != 73 || last[1].Note != 75 || last[0].HasNote() {
		t.Fatal("placement overlap, clipped source stride or last row lost")
	}
}

func plmTestSong(wide bool) []byte {
	data := make([]byte, 112)
	copy(data, "PLM\x1a\x64\x10Placed   ")
	data[54], data[57], data[58], data[59], data[60] = 1, 64, 125, 3, 8
	data[92], data[93], data[94], data[104] = 1, 1, 1, 112
	data = append(data, plmTestPattern(2, 1, 0x40, 1, 0xff, 16, 1, 0, 0, 0xff, 12, 0)...)
	binary.LittleEndian.PutUint32(data[108:], uint32(len(data)))
	header := make([]byte, 72)
	copy(header, "PLS\x1a\x48\x10Pulse")
	header[50], header[51] = 255, 64
	binary.LittleEndian.PutUint16(header[53:], 8363)
	pcm := bytes.Repeat([]byte{192}, 32)
	if wide {
		header[52] = 3
		pcm = bytes.Repeat([]byte{0, 64}, 32)
	}

	header[63], header[67] = byte(len(pcm)), byte(len(pcm))
	return append(append(data, header...), pcm...)
}

func TestPLMPlayback(t *testing.T) {
	for _, wide := range []bool{false, true} {
		data, err := PLM(bytes.NewReader(plmTestSong(wide)), nil)
		if err != nil {
			t.Fatal(err)
		}

		loaded := data.(*layout.Song[period.Hertz])
		voice := loaded.Instruments[0].Inst.(*amsPCM)
		_, pingPong := voice.Loop.(*loop.PingPong)
		begin, end, enabled := voice.PlaybackBounds()
		if loaded.Name != "Placed" || loaded.Instruments[0].SampleRate != 8363 || !enabled || begin != 0 || end != 32 || pingPong != wide {
			t.Fatal("incorrect sample loop, tuning or title")
		}

		last := loaded.Patterns[0][1].(layout.Row[period.Hertz])
		if last[0].Effect != 2 || last[0].EffectParameter != 0 || last[1].Effect != 3 || last[1].EffectParameter != 2 {
			t.Fatal("end-of-placement jump did not retain its row")
		}

		audio := renderMDLDBM(t, data, 2)
		if len(audio) != 1920 || audio[400][0] != 0 || !wide && audio[1400][0] <= 0 || wide && audio[1400][0] >= 0 {
			t.Fatalf("wrong delayed unsigned PCM, wide=%v", wide)
		}
	}
}

func TestPLMRelativeStart(t *testing.T) {
	input := plmTestSong(false)
	input[147], input[148] = 22, 128
	for index := range input[len(input)-16:] {
		input[len(input)-16+index] = 64
	}

	data, err := PLM(bytes.NewReader(input), nil)
	if err != nil {
		t.Fatal(err)
	}

	if audio := renderMDLDBM(t, data, 1); audio[30][0] >= 0 {
		t.Fatal("50 percent offset must start inside the negative half")
	}
}

func TestPLMRelativeStartAfterJump(t *testing.T) {
	template := plmTestSong(false)
	long := bytes.Clone(template[154:])
	copy(long[72+16:], bytes.Repeat([]byte{64}, 16))
	short := bytes.Clone(long[:72+8])
	short[63], short[67] = 8, 8
	play := func(skipped, note, instrument byte) []mixing.StereoFrame {
		input := make([]byte, 124)
		copy(input, template[:100])
		input[59], input[92], input[93], input[94] = 1, 2, 2, 2
		copy(input[100:], []byte{0, 0, 0, 0, 2, 0, 0, 1})
		jump := plmTestPattern(2, 1, 0x40, 1, 64, 11, 1, 0x51, skipped, 64, 0, 0)
		target := plmTestPattern(1, 1, note, instrument, 64, 22, 128)
		for slot, block := range [][]byte{jump, target, long, short} {
			binary.LittleEndian.PutUint32(input[108+slot*4:], uint32(len(input)))
			input = append(input, block...)
		}

		data, err := PLM(bytes.NewReader(input), nil)
		if err != nil {
			t.Fatal(err)
		}

		return renderMDLDBM(t, data, 2)
	}

	for _, note := range []byte{0, 0x40} {
		control := play(1, note, 0)
		if control[960+30][0] >= 0 || !slices.Equal(control, play(2, note, 0)) {
			t.Errorf("skipped instrument changed PLM relative offset for note %x", note)
		}
	}

	if audio := play(1, 0x40, 2); audio[960+30][0] <= 0 {
		t.Fatal("explicit PLM instrument did not override the previous instrument")
	}
}

func TestPLMAlignedFinalRowAudio(t *testing.T) {
	template := plmTestSong(false)
	input := make([]byte, 120)
	copy(input, template[:100])
	input[54], input[59], input[60], input[61], input[93], input[94] = 2, 1, 0, 15, 2, 2
	copy(input[100:], []byte{63, 0, 1, 1, 62, 0, 0, 0})
	left := plmTestPattern(2, 1, 0x40, 1, 64, 0, 0, 0, 0, 255, 0, 0)
	right := plmTestPattern(1, 1, 0x40, 1, 64, 0, 0)
	for slot, block := range [][]byte{left, right, template[154:]} {
		binary.LittleEndian.PutUint32(input[108+slot*4:], uint32(len(input)))
		input = append(input, block...)
	}

	data, err := PLM(bytes.NewReader(input), nil)
	if err != nil {
		t.Fatal(err)
	}

	loaded := data.(*layout.Song[period.Hertz])
	if len(loaded.Patterns) != 1 || len(loaded.Patterns[0]) != 64 {
		t.Fatal("exact pattern boundary gained or lost a row")
	}

	audio := renderMDLDBM(t, data, 64)
	before, last := audio[62*960+400], audio[63*960+400]
	if audio[61*960+400][0] != 0 || before[0] <= before[1] || last[1] <= before[1] || last[0] <= 0 {
		t.Fatal("expected left voice to continue under the right voice on the final row")
	}
}

func TestPLMInvalid(t *testing.T) {
	input := plmTestSong(false)
	for length := range len(input) {
		if _, err := PLM(bytes.NewReader(input[:length]), nil); err == nil {
			t.Fatalf("accepted %d bytes", length)
		}
	}

	for _, offset := range []int{0, 4, 5, 54, 94, 102, 103, 107, 111, 116, 154, 221} {
		invalid := bytes.Clone(input)
		invalid[offset] = 255
		if _, err := PLM(bytes.NewReader(invalid), nil); err == nil {
			t.Fatalf("accepted damaged field at %d", offset)
		}
	}
}
