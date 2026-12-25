package load

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/instrument"
)

func nruFixture() []byte {
	data := make([]byte, 1084+1024+64)
	for slot := range 31 {
		data[slot*16+13] = 1
	}

	sample := data[30*16:]
	binary.BigEndian.PutUint16(sample, 48)
	binary.BigEndian.PutUint32(sample[2:], 0x12000)
	binary.BigEndian.PutUint16(sample[6:], 32)
	binary.BigEndian.PutUint32(sample[8:], 0x12010)
	binary.BigEndian.PutUint16(sample[12:], 24)
	binary.BigEndian.PutUint16(sample[14:], 0xffb8)
	data[950] = 1
	copy(data[1080:], "M.K.")
	for offset := 1084; offset < 1084+1024; offset += 4 {
		data[offset] = 0x0c
	}

	copy(data[1084:], []byte{0x0c, 0x37, 2, 31 << 3, 0, 4, 26, 16 << 3, 0x3c, 6, 72, 8})
	for index := range 64 {
		data[1084+1024+index] = byte(0x80 + index)
	}

	return data
}

func TestNoiseRunnerHeader(t *testing.T) {
	header := nruFixture()[:1084]
	if !LooksLikeNoiseRunner(header) || LooksLikeNoiseRunner(header[:1083]) {
		t.Fatal("expected a complete NoiseRunner header without pattern or sample data")
	}

	ordinary := make([]byte, 1084)
	copy(ordinary[950:], header[950:])
	ordinary[43], ordinary[45] = 32, 48
	if LooksLikeNoiseRunner(ordinary) {
		t.Fatal("accepted ordinary M.K. sample headers")
	}

	for offset, value := range map[int]byte{
		1: 65, 2: 0x20, 5: 1, 11: 1, 13: 0, 487: 31, 491: 17, 495: 0xff,
		950: 128, 952: 64, 953: 1, 1080: 'U',
	} {
		bad := append([]byte(nil), header...)
		bad[offset] = value
		if LooksLikeNoiseRunner(bad) {
			t.Errorf("accepted invalid header at byte %d", offset)
		}
	}
}

func TestNoiseRunnerMODEvents(t *testing.T) {
	raw := nruFixture()
	loaded, err := NoiseRunner(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	ordinary := make([]byte, len(raw))
	copy(ordinary[950:1084], raw[950:1084])
	copy(ordinary[20+30*30+22:], []byte{0, 32, 1, 48, 0, 8, 0, 24})
	copy(ordinary[1084:], []byte{0x13, 0x58, 0xf0, 0x37, 0x11, 0xac, 0x03, 4, 0, 113, 0x1f, 6})
	copy(ordinary[1084+1024:], raw[1084+1024:])
	control, err := MOD(bytes.NewReader(ordinary), nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := NoiseRunner(bytes.NewReader(ordinary), nil); err == nil {
		t.Fatal("accepted standard four-byte MOD events")
	}

	data := loaded.(*layout.Song)
	row := data.Patterns[0][0].(layout.Row)
	want := control.(*layout.Song).Patterns[0][0].(layout.Row)
	if !slices.Equal(row, want) || len(row) != 3 || row[0].Instrument != 31 || row[1].Instrument != 16 {
		t.Fatalf("NoiseRunner row %+v differs from MOD %+v",
			row,
			want)
	}

	sample := data.Instruments[30]
	pcm := sample.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
	if start, wrapped := pcm.SustainLoop.CalcPos(64, 64); !wrapped || start != 16 || sample.SampleRate != 8413 || sample.Static.Volume != 48 {
		t.Fatal("incorrect NoiseRunner bank, finetune or address-relative loop")
	}

	amfPlayRow(t, data, 6)
	if frame, err := pcm.Sample.Read(); err != nil || frame.Get(0) != -1 {
		t.Fatal("incorrect signed NoiseRunner sample")
	}
}

func TestNoiseRunnerInvalidPayload(t *testing.T) {
	raw := nruFixture()
	for _, size := range []int{1083, 1084 + 1023, len(raw) - 1} {
		if _, err := NoiseRunner(bytes.NewReader(raw[:size]), nil); err == nil {
			t.Errorf("accepted truncated file of %d bytes", size)
		}
	}

	for _, invalid := range [][2]byte{{0, 1}, {0, 64}, {2, 1}, {2, 74}, {3, 7}} {
		bad := bytes.Clone(raw)
		bad[1084+1020+int(invalid[0])] = invalid[1]
		if _, err := NoiseRunner(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("accepted malformed final cell: %v", invalid)
		}
	}
}
