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

func ptmFixture() []byte {
	raw := make([]byte, 996)
	copy(raw, "PTM test")
	copy(raw[28:], []byte{26, 3, 2, 0, 2, 0, 2, 0, 3, 0, 2})
	copy(raw[44:], "PTMF")
	raw[64], raw[65], raw[96] = 0x10, 15, 1
	raw[352], raw[354] = 896/16, 800/16
	for slot, offset := range []int{992, 976} {
		header := raw[608+slot*80:]
		header[0], header[13] = 5, 48
		binary.LittleEndian.PutUint16(header[14:], 8363)
		binary.LittleEndian.PutUint32(header[18:], uint32(offset))
		header[22], header[30] = 4, 5
		if slot == 1 {
			header[0], header[22], header[26], header[30] = 0x1d, 8, 2, 8
		}

		copy(header[48:], []string{"byte", "wide"}[slot])
		copy(header[76:], "PTMS")
	}

	copy(raw[800:], []byte{0xff, 1, 1, 1, 1, 1, 0xe0, 61, 1, 15, 3, 48, 0x61, 49, 2, 8, 128, 0, 0x20, 254, 0, 0})
	copy(raw[896:], []byte{0x61, 60, 2, 9, 6, 0x40, 0x11, 3})
	copy(raw[976:], []byte{1, 63, 2, 126, 65, 255, 1, 63})
	copy(raw[992:], []byte{64, 64, 255, 1})
	return raw
}

func TestPTM(t *testing.T) {
	loaded, err := PTM(bytes.NewReader(ptmFixture()), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	if data.Name != "PTM test" || data.NumChannels != 2 || data.InitialTempo != 6 || data.InitialBPM != 125 || !slices.Equal(data.OrderList, []index.Pattern{1, 0}) || len(data.Patterns) != 3 || len(data.Patterns[2]) != 64 || data.Patterns[2][0].(layout.Row)[0].What != 0 {
		t.Fatal("incorrect PTM order, speed or empty segment")
	}

	if data.ChannelSettings[0].InitialPanning != panning.FromMOD(4) || data.ChannelSettings[1].InitialPanning != panning.FromMOD(244) {
		t.Fatal("incorrect PTM channel pan")
	}

	first := data.Patterns[1][0].(layout.Row)
	next := data.Patterns[0][0].(*ptmOffsetRow).Row
	if first[0].Note != 0x40 || first[0].Volume != 48 || first[1].Instrument != 2 || first[1].Note != 0x30 || first[1].Command != 'S'-'@' || first[1].Info != 0x8f || data.Patterns[1][1].(layout.Row)[0].Note != 0xfe || next[0].Command != 'Q'-'@' || next[1].Command != 'O'-'@' || next[1].Info != 6 {
		t.Fatal("incorrect PTM segment, packed event or wide offset")
	}

	if frames := amfPlayRow(t, data, 3); frames != 2880 {
		t.Fatalf("PTM row rendered %d frames", frames)
	}

	for slot, want := range [][]int16{{16384, -32768, 32512, -32768}, {16385, -16318, 1, 16385}} {
		inst := data.Instruments[slot]
		pcm := inst.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
		if inst.SampleRate != 16726 || pcm.Sample.Length() != len(want) || !pcm.SustainLoop.Enabled() {
			t.Fatalf("incorrect PTM instrument %d", slot)
		}

		if slot == 1 {
			repeat, ok := pcm.SustainLoop.(*loop.PingPong)
			if !ok || repeat.Begin != 1 || repeat.End != 3 || inst.Static.Name != "wide" {
				t.Fatal("incorrect wide PTM loop")
			}
		}

		for _, value := range want {
			frame, err := pcm.Sample.Read()
			if err != nil || float32(frame.Get(0)) != float32(value)/32768 {
				t.Fatalf("PTM delta sample %d: want %d, got %v (%v)",
					slot,
					value,
					frame,
					err)
			}
		}
	}
}

func TestPTMWideOffset(t *testing.T) {
	load := func(offset byte) *layout.Song {
		t.Helper()
		raw := ptmFixture()
		raw[96], raw[900] = 0, offset
		header := raw[688:]
		header[0] = 0x11
		binary.LittleEndian.PutUint32(header[18:], uint32(len(raw)))
		binary.LittleEndian.PutUint32(header[22:], 2048+uint32(offset)*256)
		raw = append(raw, make([]byte, int(offset)*256)...)
		raw = append(raw, 0, 64)
		raw = append(raw, bytes.Repeat([]byte{192, 64}, 1023)...)
		loaded, err := PTM(bytes.NewReader(raw), nil)
		if err != nil {
			t.Fatal(err)
		}

		return loaded.(*layout.Song)
	}

	if !slices.Equal(dsmRender(t, load(1), 2), dsmRender(t, load(0), 2)) {
		t.Fatal("PTM 901 did not skip 128 wide sample frames")
	}
}

func TestPTMInheritedOffsetRecall(t *testing.T) {
	load := func(units byte) *layout.Song {
		t.Helper()
		raw := ptmFixture()
		clear(raw[800:976])
		copy(raw[800:], []byte{0x60, 61, 2, 9, units, 0x41, 0x0b, 1})
		copy(raw[896:], []byte{
			0x60, 61, 0, 9, 0, 0,
			0x60, 61, 0, 9, units, 0,
			0x60, 61, 1, 9, 0, 0,
		})
		for slot := range 2 {
			header := raw[ptmHeaderSize+slot*ptmSampleSize:]
			header[0] = 1 | byte(slot)*ptmWide
			binary.LittleEndian.PutUint32(header[18:], uint32(len(raw)))
			binary.LittleEndian.PutUint32(header[22:], 8192+uint32(units)*256)
			raw = append(raw, make([]byte, int(units)*256)...)
			raw = append(raw, 64)
			raw = append(raw, make([]byte, 8191)...)
		}

		loaded, err := PTM(bytes.NewReader(raw), nil)
		if err != nil {
			t.Fatal(err)
		}

		return loaded.(*layout.Song)
	}

	const ticks = 4 * 6
	want := dsmRender(t, load(0), ticks)
	for _, units := range []byte{1, 2, 3} {
		got := dsmRender(t, load(units), ticks)
		if !slices.Equal(got, want) {
			t.Fatalf("PTM 9%02x / 900 lost byte position on inherited or changed instrument", units)
		}
	}
}

func TestPTMReject(t *testing.T) {
	for _, offset := range []int{28, 30, 33, 35, 37, 39, 40, 44, 96, 353, 608 + 21, 608 + 25, 688 + 22} {
		raw := ptmFixture()
		raw[offset] = 0xfd
		if _, err := PTM(bytes.NewReader(raw), nil); err == nil {
			t.Errorf("accepted bad PTM field at %d", offset)
		}
	}

	raw := ptmFixture()
	raw[352] = 816 / 16
	if _, err := PTM(bytes.NewReader(raw), nil); err == nil {
		t.Fatal("read through the next PTM segment")
	}

	if _, err := PTM(bytes.NewReader(ptmFixture()[:995]), nil); err == nil {
		t.Fatal("accepted short PTM sample")
	}
}
