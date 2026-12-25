package load

import (
	"bytes"
	"encoding/binary"
	"reflect"
	"slices"
	"testing"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/voice/loop"
)

func TestDigiPatternLayouts(t *testing.T) {
	header := digiHeader{Channels: 2}
	plain := make([]byte, 2*64*4)
	copy(plain[4*64:], []byte{1, 172, 0x1e, 0x82})
	copy(plain[4*7:], []byte{0, 0, 14, 0x40})
	want, err := header.pattern(bytes.NewReader(plain))
	if err != nil {
		t.Fatal(err)
	}

	header.Packed = 1
	packed := make([]byte, 2+64)
	packed[1], packed[2], packed[2+7] = 72, 0x40, 0x80
	packed = append(packed, 1, 172, 0x1e, 0x82, 0, 0, 14, 0x40)
	got, err := header.pattern(bytes.NewReader(packed))
	if err != nil || !reflect.DeepEqual(got, want) || got[0][1][3] != 0x82 || got[7][0][3] != 0x40 {
		t.Fatalf("unexpected packed pattern: %v", err)
	}

	packed[1]--
	if _, err := header.pattern(bytes.NewReader(packed)); err == nil {
		t.Fatal("event crossed the packed chunk boundary")
	}
}

func digiFixture(packed bool, high byte, prefix int) []byte {
	raw := make([]byte, 1572)
	copy(raw, "DIGI Booster module\x00V1.6")
	raw[24], raw[25], raw[548] = 0x16, 2, 64
	copy(raw[610:], "Offset")
	copy(raw[642:], "Tone")
	binary.BigEndian.PutUint32(raw[176:], uint32(prefix+2048))
	binary.BigEndian.PutUint32(raw[300:], uint32(prefix))
	binary.BigEndian.PutUint32(raw[424:], 2048)
	events := [][4]byte{{1, 172, 0x1e, 0x80 | high}, {0, 0, 15, 2}, {1, 172, 0x19, 1}, {0, 0, 8, 255}, {0, 0, 14, 0x40}}
	if packed {
		raw[26] = 1
		mask := make([]byte, 64)
		mask[0], mask[1], mask[2] = 0xc0, 0xc0, 0x80
		raw = binary.BigEndian.AppendUint16(raw, uint16(len(mask)+4*len(events)))
		raw = append(raw, mask...)
		for _, event := range events {
			raw = append(raw, event[:]...)
		}
	} else {
		pattern := make([]byte, 2*64*4)
		for number, event := range events {
			copy(pattern[(number%2*64+number/2)*4:], event[:])
		}

		raw = append(raw, pattern...)
	}

	raw = append(raw, make([]byte, prefix)...)
	return append(raw, bytes.Repeat([]byte{64, 64, 192, 192, 64, 192, 192}, 293)[:2048]...)
}

func TestDigiBoosterPlayback(t *testing.T) {
	control, err := DigiBooster(bytes.NewReader(digiFixture(false, 0, 0)), nil)
	if err != nil {
		t.Fatal(err)
	}

	const ticks = 16
	want := dsmRender(t, control, ticks)
	uncut := digiFixture(false, 0, 0)
	clear(uncut[1572+8 : 1572+12])
	looping, err := DigiBooster(bytes.NewReader(uncut), nil)
	if err != nil {
		t.Fatal(err)
	}

	audible := func(frames []mixing.StereoFrame) bool {
		return slices.ContainsFunc(frames, func(frame mixing.StereoFrame) bool { return frame != (mixing.StereoFrame{}) })
	}

	continued := dsmRender(t, looping, ticks)
	if !audible(continued[len(continued)-480:]) {
		t.Fatal("uncut control did not sustain")
	}

	for _, packed := range []bool{false, true} {
		loaded, err := DigiBooster(bytes.NewReader(digiFixture(packed, 1, 65536)), nil)
		if err != nil {
			t.Fatal(err)
		}

		data := loaded.(*layout.Song)
		pcm := data.Instruments[0].Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
		repeat, ok := pcm.SustainLoop.(*loop.Normal)
		if !ok || repeat.Begin != 65536 || repeat.End != 67584 || data.Name != "Offset" || data.Instruments[0].Static.Name != "Tone" || data.NumChannels != 2 {
			t.Fatal("DigiBooster metadata or long loop")
		}

		if frames := amfPlayRow(t, data, 2); frames != 1920 {
			t.Fatalf("F02 rendered %d frames", frames)
		}

		got := dsmRender(t, data, ticks)
		row := data.Patterns[0][1].(digiRow).Row
		if !slices.Equal(got, want) || len(row) > 1 && row[1].HasCommand() {
			t.Fatalf("packed=%t: E81, 901 or robot command", packed)
		}

		cut := data.Patterns[0][2].(digiRow).PlaybackChannel(0)
		if !note.IsStop(cut.GetNote()) || !slices.Equal(got[:4*480], continued[:4*480]) || audible(got[len(got)-480:]) {
			t.Fatalf("E40 stop: note=%v last=%v",
				cut.GetNote(),
				got[len(got)-1])
		}
	}
}

func TestDigiBoosterHighPatterns(t *testing.T) {
	const headerSize, patternSize = 1572, 2 * 64 * 4
	raw := digiFixture(false, 0, 0)
	control, err := DigiBooster(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	input := append(bytes.Clone(raw[:headerSize]), make([]byte, 254*patternSize)...)
	input[46], input[47], input[48], input[49] = 255, 1, 254, 255
	input = append(input, raw[headerSize:headerSize+patternSize]...)
	input = append(input, raw[headerSize:]...)
	loaded, err := DigiBooster(bytes.NewReader(input), nil)
	if err != nil {
		t.Fatal(err)
	}

	orders := loaded.(*layout.Song).OrderList
	if orders[0] >= index.NextPattern || orders[1] >= index.NextPattern || orders[0] == orders[1] || !slices.Equal(dsmRender(t, loaded, 3), dsmRender(t, control, 3)) {
		t.Fatalf("lost DigiBooster patterns 254 and 255: orders %v", orders)
	}
}

func TestDigiBoosterOffsetMemory(t *testing.T) {
	play := func(high byte, prefix int, effect byte) []mixing.StereoFrame {
		raw := digiFixture(false, high, prefix)
		copy(raw[1572:], []byte{0, 0, 14, 0x80 | high, 0, 0, 15, 150, 1, 172, 0x10 | effect, effect & 1})
		loaded, err := DigiBooster(bytes.NewReader(raw), nil)
		if err != nil {
			t.Fatal(err)
		}

		return dsmRender(t, loaded, 6)
	}

	control := play(0, 0, 0)
	if !slices.Equal(play(1, 65536+256, 9), control) {
		t.Fatal("F96 changed the remembered E81 high offset or 901 lost its low byte")
	}
}

func TestDigiBoosterReject(t *testing.T) {
	raw := digiFixture(true, 0, 0)
	for offset, value := range map[int]byte{0: 'X', 2: 'M', 19: 1, 25: 0, 47: 128, 48: 1, 176: 255} {
		bad := slices.Clone(raw)
		bad[offset] = value
		if _, err := DigiBooster(bytes.NewReader(bad), nil); err == nil {
			t.Fatalf("accepted invalid DigiBooster field at %d", offset)
		}
	}

	for _, bad := range [][]byte{[]byte("DBM0"), raw[:1571], raw[:len(raw)-1]} {
		if _, err := DigiBooster(bytes.NewReader(bad), nil); err == nil {
			t.Fatal("accepted short or foreign DigiBooster file")
		}
	}
}
