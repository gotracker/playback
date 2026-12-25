package load

import (
	"bytes"
	"testing"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
)

func gmcFixture() []byte {
	const sampleOffset = 444 + 2*1024
	raw := make([]byte, sampleOffset+136)
	copy(raw, []byte{0, 1, 0, 2, 0, 4, 0, 32, 0, 2, 0, 4, 0, 2, 0, 2})
	copy(raw[14*16+4:], []byte{0, 64, 0, 64, 0, 0, 0, 0, 0, 16})
	copy(raw[243:], []byte{3, 4, 0, 0, 0, 4, 0, 12, 0})
	copy(raw[444+1024:], []byte{
		1, 0xac, 0xf8, 3, 3, 0x58, 0x13, 0xa0, 0, 113, 0x11, 4, 0, 214, 0x12, 1,
		0, 0, 6, 9, 0, 0, 7, 9, 0, 0, 3, 0x90, 0, 0, 2, 0,
		0xff, 0xfe, 0, 20, 0, 0, 8, 40, 0, 0, 4, 0x12, 0, 0, 5, 2,
	})
	copy(raw[444+1020:], []byte{1, 0x53, 0x10, 0x37})
	copy(raw[sampleOffset:], bytes.Repeat([]byte{64}, 8))
	copy(raw[sampleOffset+8:], bytes.Repeat([]byte{128, 64}, 64))
	return raw
}

func TestGMCPlayback(t *testing.T) {
	raw := gmcFixture()
	if !LooksLikeGMC(raw[:1084]) || LooksLikeGMC(raw[:443]) {
		t.Fatal("incorrect GMC probe")
	}

	loaded, err := GMC(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	if data.NumChannels != 4 || len(data.Instruments) != 15 || len(data.Patterns) != 2 || len(data.OrderList) != 3 || data.OrderList[0] != 1 || data.OrderList[1] != 0 || data.OrderList[2] != 1 {
		t.Fatalf("wrong GMC orders: %v", data.OrderList)
	}

	first := data.Patterns[1][0].(layout.Row)
	for lane, note := range []byte{0x40, 0x30, 0x5b, 0x50} {
		if byte(first[lane].Note) != note {
			t.Fatalf("wrong GMC note at %d: %+v",
				lane,
				first[lane])
		}
	}

	if first[0].Instrument != 15 || first[0].MODEffect != 0xf03 || first[1].Volume != 32 || first[2].Command != 'F'-'@' || first[3].Command != 'E'-'@' {
		t.Fatalf("wrong GMC effects: %+v", first)
	}

	second := data.Patterns[1][1].(layout.Row)
	if second[0].MODEffect != 0xe00 || second[1].MODEffect != 0xe01 || second[3].HasCommand() {
		t.Fatalf("wrong GMC filters or auto slides: %+v", second)
	}

	if !data.ChannelSettings[2].Memory.Shared.AmigaSlides || second[2].MODEffect != 0xc10 || second[2].Volume != 16 || second[2].Command != 'F'-'@' || second[2].Info != 4 {
		t.Fatalf("wrong volume during GMC portamento: %+v", second[2])
	}

	third := data.Patterns[1][2].(layout.Row)
	if third[0].Note != 0xfe || third[0].HasCommand() || third[1].Command != 1 || third[1].Info != 40 || third[2].MODEffect != 0xd12 || third[3].MODEffect != 0xb02 {
		t.Fatalf("wrong GMC flow: %+v", third)
	}

	if last := data.Patterns[0][63].(layout.Row)[3]; last.MODPeriod != 339 || last.HasCommand() {
		t.Fatalf("wrong last GMC cell: %+v", last)
	}

	pcm := data.Instruments[14].Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
	if pos, wrapped := pcm.SustainLoop.CalcPos(128, 128); !wrapped || pos != 96 {
		t.Fatal("incorrect implicit tail loop")
	}

	if frame, err := pcm.Sample.Read(); err != nil || frame.Get(0) != -1 {
		t.Fatal("incorrect GMC signed sample addressing")
	}

	amfPlayRow(t, data, 3)
}

func TestGMCSkipPattern(t *testing.T) {
	raw := gmcFixture()
	raw[246] = 0xfc
	loaded, err := GMC(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	if data.OrderList[1] != index.NextPattern || len(data.Patterns) != 2 {
		t.Fatalf("wrong pattern 63 handling: %v", data.OrderList)
	}

	raw[244], raw[248] = 0xfc, 0xfc
	if LooksLikeGMC(raw) {
		t.Fatal("accepted a sequence with no playable patterns")
	}
}

func TestGMCRejectsLookalikes(t *testing.T) {
	raw := gmcFixture()
	for offset, value := range map[int]byte{
		1: 32, 3: 1, 4: 128, 6: 1, 7: 65, 9: 32, 11: 1, 13: 5, 14: 128, 15: 3,
		240: 1, 241: 1, 242: 1, 243: 101, 244: 3, 245: 1, 443: 1,
	} {
		bad := bytes.Clone(raw)
		bad[offset] = value
		if LooksLikeGMC(bad[:1084]) {
			t.Errorf("accepted GMC lookalike at byte %d", offset)
		}

		if _, err := GMC(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("decoded invalid GMC header at byte %d", offset)
		}
	}

	for offset, value := range map[int]byte{243: 0, 244: 8, 444: 0x10, 444 + 1024 + 43: 0x64, 444 + 1024 + 47: 5} {
		bad := bytes.Clone(raw)
		bad[offset] = value
		if _, err := GMC(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("accepted invalid GMC reference or event at byte %d", offset)
		}
	}

	for _, size := range []int{443, 444 + 2*1024 - 1, len(raw) - 1} {
		if _, err := GMC(bytes.NewReader(raw[:size]), nil); err == nil {
			t.Errorf("accepted truncated GMC of %d bytes", size)
		}
	}
}
