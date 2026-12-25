package load

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/instrument"
)

func imsFixture() []byte {
	const sampleOffset = 1084 + 3*768
	raw := make([]byte, sampleOffset+136)
	copy(raw, "Images")
	copy(raw[42:], []byte{0, 4, 0, 32})
	raw[43+30] = 1
	copy(raw[20+30*16:], "Lead")
	copy(raw[42+30*16:], []byte{0, 64, 0, 64, 0, 4, 0, 60})
	copy(raw[950:], []byte{3, 1, 1, 0, 1})
	binary.BigEndian.PutUint32(raw[1080:], sampleOffset)
	for offset := 1084; offset < sampleOffset; offset += 3 {
		raw[offset] = 63
	}

	copy(raw[1084+768:], []byte{0x40, 0x1f, 3, 12, 0x1c, 32, 63, 0xa, 2, 47, 0x10, 0x37})
	copy(raw[1084+765:], []byte{24, 0x1d, 0x12})
	copy(raw[sampleOffset:], bytes.Repeat([]byte{64}, 8))
	copy(raw[sampleOffset+8:], bytes.Repeat([]byte{128, 64}, 64))
	return raw
}

func TestIMSPlayback(t *testing.T) {
	raw := imsFixture()
	if !LooksLikeIMS(raw[:1084]) || LooksLikeIMS(raw[:1083]) {
		t.Fatal("incorrect IMS probe")
	}

	loaded, err := IMS(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	if data.Name != "Images" || data.NumChannels != 4 || len(data.Patterns) != 3 || len(data.OrderList) != 3 || data.OrderList[0] != 1 || data.OrderList[1] != 0 || data.OrderList[2] != 1 || data.RestartOrder != 1 {
		t.Fatalf("incorrect sequence: %v, restart %d",
			data.OrderList,
			data.RestartOrder)
	}

	row := data.Patterns[1][0].(layout.Row)
	if row[0].Instrument != 17 || row[0].MODPeriod != 1712 || row[0].Command != 1 || row[1].MODPeriod != 856 || row[1].MODEffect != 0xc20 || row[2].MODPeriod != 0 || row[2].Command != 'D'-'@' || row[3].MODPeriod != 113 || row[3].Command != 'J'-'@' {
		t.Fatalf("wrong packed IMS events: %+v", row)
	}

	if last := data.Patterns[0][63].(layout.Row)[3]; last.MODPeriod != 428 || last.Command != 'C'-'@' || last.MODEffect != 0xd12 {
		t.Fatalf("wrong IMS break: %+v", last)
	}

	lead := data.Instruments[16]
	pcm := lead.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
	if pos, wrapped := pcm.SustainLoop.CalcPos(128, 128); !wrapped || pos != 8 || lead.Static.Name != "Lead" {
		t.Fatal("incorrect IMS lead or loop")
	}

	if frame, err := pcm.Sample.Read(); err != nil || frame.Get(0) != -1 {
		t.Fatal("incorrect IMS sample position or sign")
	}

	amfPlayRow(t, data, 3)
}

func TestIMSRejectsLookalikes(t *testing.T) {
	raw := imsFixture()
	for offset, value := range map[int]byte{
		0: 0x80, 42: 0x81, 44: 1, 45: 65, 47: 9, 49: 5,
		950: 0, 951: 4, 953: 3, 1079: 3, 1080: 'M', 1083: 1,
	} {
		bad := bytes.Clone(raw)
		bad[offset] = value
		if LooksLikeIMS(bad[:1084]) {
			t.Errorf("accepted IMS lookalike at byte %d", offset)
		}

		if _, err := IMS(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("decoded invalid IMS header at byte %d", offset)
		}
	}

	bad := bytes.Clone(raw)
	clear(bad[20:950])
	if LooksLikeIMS(bad) {
		t.Fatal("accepted IMS without samples")
	}

	for _, note := range []byte{48, 62, 0x80, 0xff} {
		bad := bytes.Clone(raw)
		bad[1084+3*768-3] = note
		if _, err := IMS(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("accepted invalid IMS packed note/instrument %02x", note)
		}
	}

	for _, size := range []int{1083, 1084 + 3*768 - 1, len(raw) - 1} {
		if _, err := IMS(bytes.NewReader(raw[:size]), nil); err == nil {
			t.Errorf("accepted truncated IMS of %d bytes", size)
		}
	}
}
