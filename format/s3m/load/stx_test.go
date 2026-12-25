package load

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
)

func stxFixture(prefixed bool) []byte {
	raw := make([]byte, 1088)
	copy(raw, "STX pointer test")
	copy(raw[20:], "!Scream!")
	raw[28] = 0x1a
	raw[32], raw[34], raw[36] = 10, 4, 6
	raw[42], raw[43], raw[44] = 53, 0x1f, 1
	raw[48], raw[50], raw[52] = 2, 2, 4
	copy(raw[60:], "SCRM")
	copy(raw[64:], []byte{36, 0, 13, 0})
	copy(raw[128:], []byte{1, 9, 9, 9, 9, 0, 8, 8, 8, 8, 99, 7, 7, 7, 7, 1})
	copy(raw[160:], []byte{49, 0, 23, 0})
	for number, offset := range []int{576, 208} {
		slot := raw[offset:]
		slot[0], slot[14], slot[16], slot[24], slot[28], slot[31] = 1, byte(67-number), 16, 16, 60, 1
		binary.LittleEndian.PutUint32(slot[32:], 8363)
		copy(slot[1:], []string{"first", "second"}[number])
		copy(slot[76:], "SCRS")
		copy(raw[1072-number*16:], bytes.Repeat([]byte{byte(32 + number*160)}, 16))
	}

	for number, offset := range []int{784, 368} {
		events := []byte{0x21, 0x12, 1}
		if number == 1 {
			events = []byte{0xe7, 0x31, 88, 50, 1, 0x13, 0xe3, 0x20, 2, 45, 1, 0x48}
		}

		if prefixed {
			raw[offset] = byte(len(events) + 64)
			if number == 0 {
				raw[28] = raw[offset]
			}

			offset += 2
		}

		copy(raw[offset:], events)
	}

	return raw
}

func TestSTX(t *testing.T) {
	for _, prefixed := range []bool{false, true} {
		raw := stxFixture(prefixed)
		if !LooksLikeSTX(raw[:1084]) || LooksLikeSTM(raw) || LooksLikeSTX(stmFixture(21, 99)) {
			t.Fatal("STX and STM detection overlap")
		}

		loaded, err := STX(bytes.NewReader(raw), nil)
		if err != nil {
			t.Fatal(err)
		}

		data := loaded.(*layout.Song)
		if data.Name != "STX pointer test" || data.NumChannels != 4 || !slices.Equal(data.OrderList, []index.Pattern{1, 0}) || data.InitialTempo != 1 || data.InitialBPM != 10 || data.GlobalVolume != 53 {
			t.Fatal("STX order stride, tempo or level was lost")
		}

		first, second := data.Patterns[0][0].(layout.Row)[1], data.Patterns[1][0].(layout.Row)[3]
		if first.Instrument != 1 || first.Note != 0x32 || second.Instrument != 2 || second.Note != 0x40 || second.Volume != 45 || second.Info != 4 {
			t.Fatalf("wrong pattern references: %+v, %+v",
				first,
				second)
		}

		inst := data.Instruments[1]
		pcm := inst.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
		frame, err := pcm.Sample.Read()
		if err != nil || inst.Static.Name != "second" || float32(frame.Get(0)) != -0.5 {
			t.Fatal("wrong STX instrument or signed PCM pointer")
		}

		if frames := amfPlayRow(t, data, 4); frames != 4*(120000/113) {
			t.Fatalf("packed STX A48 duration: %d frames", frames)
		}
	}
}

func TestSTXOrderEnd(t *testing.T) {
	raw := stxFixture(false)
	raw[368+10] = 0
	data, err := STX(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	if frames := amfPlayRow(t, data, 1); frames != 48000*5965/23863 {
		t.Fatalf("initial STX timing 1F: %d frames", frames)
	}

	stmCheckEnd(t, data, 2*64)
}

func TestSTXRejectInvalid(t *testing.T) {
	raw := stxFixture(true)
	for _, offset := range []int{20, 29, 32, 34, 36, 44, 48, 50, 52, 60, 64, 66, 128, 160, 162, 208 + 13, 208 + 19, 368 + 1, 368 + 10} {
		bad := slices.Clone(raw)
		bad[offset] = 0xff
		if _, err := STX(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("accepted corrupt STX field at %d", offset)
		}
	}

	for _, end := range []int{0, 63, 145, 163, 275, 415, 849, len(raw) - 1} {
		if _, err := STX(bytes.NewReader(raw[:end]), nil); err == nil {
			t.Errorf("accepted truncated STX at %d", end)
		}
	}

	for _, tail := range [][]byte{{0x20, 0x30}, {0x40}, {0x80, 1}, {0xe3, 0x30, 1, 45, 1}} {
		if _, err := stxPattern(append(make([]byte, 63), tail...), 2); err == nil {
			t.Errorf("accepted incomplete STX cell %x", tail)
		}
	}
}
