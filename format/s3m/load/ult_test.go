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
	"github.com/gotracker/playback/voice/loop"
)

func ultFixture(version byte, first []byte, offset int) []byte {
	raw := make([]byte, 48+32)
	copy(raw, "MAS_UTrack_V001ULT test    ")
	raw[14], raw[47] = version, 1
	raw = append(raw, 2)
	for slot := range 2 {
		header := make([]byte, 64)
		copy(header, "tone")
		binary.LittleEndian.PutUint32(header[52:], 100)
		binary.LittleEndian.PutUint32(header[56:], uint32(100+offset+2048))
		header[60] = 255
		if slot == 1 {
			header[44], header[48], header[56], header[60], header[61] = 2, 8, 104, 128, 28
			header[57], header[58] = 0, 0
		}

		if version == '4' {
			binary.LittleEndian.PutUint16(header[62:], []uint16{8363, 9000}[slot])
			header = append(header, 0, 0)
		}

		raw = append(raw, header...)
	}

	orders := bytes.Repeat([]byte{0xff}, 256)
	orders[0], orders[1] = 0, 1
	raw = append(raw, orders...)
	raw = append(raw, 1, 1)
	if version >= '3' {
		raw = append(raw, 15, 0)
	}

	raw = append(raw, 0xfc, 2, 37, 1)
	raw = append(raw, first...)
	raw = append(raw, 0, 0, 0xbc, 128, 15, 0, 0, 0x00, 0x37, 0, 0, 0, 0x07, 0x13, 0)
	raw = append(raw, 0xfc, 59, 0, 0, 0, 0, 0)
	raw = append(raw, 0xfc, 64, 25, 2, 0x0f, 0, 0)
	raw = append(raw, 0xfc, 64, 0, 0, 0, 0, 0)
	raw = append(raw, 0xfc, 64, 13, 1, 0, 0, 0)
	raw = append(raw, make([]byte, offset)...)
	raw = append(raw, bytes.Repeat([]byte{64, 64, 192, 192}, 512)...)
	return append(raw, 1, 64, 0, 192, 0, 64, 0, 32)
}

func TestULTRevisions(t *testing.T) {
	for version := byte('1'); version <= '4'; version++ {
		raw := ultFixture(version, []byte{0xfc, 192, 3}, 0)
		loaded, err := ULT(bytes.NewReader(raw), nil)
		if err != nil {
			t.Fatal(err)
		}

		data := loaded.(*layout.Song)
		if data.Name != "ULT test" || data.NumChannels != 2 || len(data.Patterns) != 2 || !slices.Equal(data.OrderList, []index.Pattern{0, 1}) || data.InitialTempo != 6 || data.InitialBPM != 125 {
			t.Fatalf("incorrect ULT v%c header", version)
		}

		left, right := byte(64), byte(192)
		if version >= '3' {
			left, right = 248, 8
		}

		if data.ChannelSettings[0].InitialPanning != panning.FromMOD(left) || data.ChannelSettings[1].InitialPanning != panning.FromMOD(right) {
			t.Fatalf("ULT v%c pan table", version)
		}

		pattern := data.Patterns[0]
		first := pattern[0].(layout.Row)[0]
		pan := pattern[2].(layout.Row)[0]
		if first.Note != 0x40 || first.Instrument != 1 || first.Volume != 48 || first.Command != 'A'-'@' || first.Info != 3 || pattern[1].(layout.Row)[0] != first || pan.Volume != 32 || pan.Command != 'S'-'@' || pan.Info != 0x8f {
			t.Fatalf("ULT v%c repeated event or paired commands", version)
		}

		if pattern[3].(layout.Row)[0].HasCommand() != (version >= '3') || pattern[4].(layout.Row)[0].HasCommand() != (version == '4') {
			t.Fatalf("ULT v%c arpeggio or tremolo availability", version)
		}

		last := data.Patterns[1][63].(*ultRow)
		if last.Row[0].Note != 0x30 || last.Row[0].Info != 6 || !last.extra[0].reset || last.Row[1].Note != 0x20 {
			t.Fatalf("ULT v%c channel-major track order or speed reset", version)
		}

		inst := data.Instruments[1]
		pcm := inst.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
		repeat, ok := pcm.SustainLoop.(*loop.PingPong)
		if !ok || repeat.Begin != 1 || repeat.End != 4 || pcm.Sample.Length() != 4 || inst.Static.Volume != 32 || inst.SampleRate != 16726 && version != '4' || inst.SampleRate != 18000 && version == '4' {
			t.Fatalf("ULT v%c sample length, loop or tuning", version)
		}

		if frame, err := pcm.Sample.Read(); err != nil || float32(frame.Get(0)) != 16385.0/32768 {
			t.Fatalf("ULT v%c signed 16-bit PCM", version)
		}

		if frames := amfPlayRow(t, data, 3); frames != 2880 {
			t.Fatalf("ULT v%c rendered %d frames",
				version,
				frames)
		}
	}
}

func TestULTOffsets(t *testing.T) {
	for version := byte('1'); version <= '4'; version++ {
		control, err := ULT(bytes.NewReader(ultFixture(version, []byte{0, 0, 0}, 0)), nil)
		if err != nil {
			t.Fatal(err)
		}

		want := dsmRender(t, control, 3)
		for _, test := range []struct {
			pair   []byte
			offset int
		}{
			{[]byte{0x09, 1, 0}, 1024},
			{[]byte{0x90, 0, 1}, 1024},
			{[]byte{0x99, 64, 1}, 1280},
			{[]byte{0x09, 64, 0}, 65536},
			{[]byte{0x99, 64, 64}, 65792},
		} {
			data, err := ULT(bytes.NewReader(ultFixture(version, test.pair, test.offset)), nil)
			if err != nil {
				t.Fatal(err)
			}

			if !slices.Equal(dsmRender(t, data, 3), want) {
				t.Fatalf("ULT v%c offset %x did not start at frame %d",
					version,
					test.pair,
					test.offset)
			}
		}
	}
}

func TestULTExtendedOffsetRecall(t *testing.T) {
	for _, offset := range []int{65536, 65792} {
		pair := []byte{0x99, byte(offset / 4), byte(offset / 1024)}
		raw := ultFixture('4', pair, offset)
		track := bytes.Index(raw, []byte{0xfc, 2, 37, 1})
		if track < 0 {
			t.Fatal("missing ULT track")
		}

		control, err := ULT(bytes.NewReader(raw), nil)
		if err != nil {
			t.Fatal(err)
		}

		raw[track+1] = 1
		raw = slices.Insert(raw, track+7, 37, 1, 0x09, 0, 0)
		loaded, err := ULT(bytes.NewReader(raw), nil)
		if err != nil {
			t.Fatal(err)
		}

		if !slices.Equal(dsmRender(t, loaded, 9), dsmRender(t, control, 9)) {
			t.Fatalf("900 did not recall offset %#x", offset)
		}
	}
}

func TestULTPairedTiming(t *testing.T) {
	loaded, err := ULT(bytes.NewReader(ultFixture('4', []byte{0xff, 3, 150}, 0)), nil)
	if err != nil {
		t.Fatal(err)
	}

	if frames := amfPlayRow(t, loaded, 3); frames != 2400 {
		t.Fatalf("ULT paired speed and tempo rendered %d frames", frames)
	}
}

func TestULTReject(t *testing.T) {
	const track = 48 + 32 + 1 + 2*66 + 256 + 2 + 2
	raw := ultFixture('4', []byte{0, 0, 0}, 0)
	for _, end := range []int{47, track - 1, track + 6, len(raw) - 1} {
		if _, err := ULT(bytes.NewReader(raw[:end]), nil); err == nil {
			t.Fatalf("accepted truncated ULT at %d", end)
		}
	}

	for offset, value := range map[int]byte{0: 0, 14: '5', 81 + 59: 255, track - 4: 32, track + 1: 0, track + 8 + 15: 65} {
		bad := slices.Clone(raw)
		bad[offset] = value
		if _, err := ULT(bytes.NewReader(bad), nil); err == nil {
			t.Fatalf("accepted invalid ULT at %d", offset)
		}
	}
}
