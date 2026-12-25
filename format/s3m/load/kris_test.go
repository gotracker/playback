package load

import (
	"bytes"
	"slices"
	"testing"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing"
)

func krisFixture() []byte {
	raw := make([]byte, 1984+4*256)
	copy(raw, "ChipTracker track test")
	copy(raw[22:], "square   ")
	copy(raw[44:], []byte{0, 8, 0, 64, 0, 0, 0, 8})
	copy(raw[952:], "KRIS")
	raw[956], raw[957] = 2, 1
	copy(raw[958:], []byte{2, 0xf4, 0, 0, 3, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0, 255, 0})
	for offset := 1984; offset < len(raw); offset += 4 {
		raw[offset] = 0xa8
	}

	copy(raw[1984+2*256:], []byte{0x60, 1, 0x0f, 3})
	copy(raw[1984+3*256:], []byte{0xa8, 0, 0x0d, 0})
	raw = append(raw, bytes.Repeat([]byte{80}, 8)...)
	return append(raw, bytes.Repeat([]byte{176}, 8)...)
}

func TestChipTrackerRepeatedTrack(t *testing.T) {
	loaded, err := ChipTracker(bytes.NewBuffer(krisFixture()), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	if data.Name != "ChipTracker track test" || data.NumChannels != 4 || data.RestartOrder != 1 || len(data.OrderList) != 2 || data.OrderList[0] != 0 || data.OrderList[1] != 1 {
		t.Fatal("incorrect KRIS title or order mapping")
	}

	first, second := data.Patterns[0][0].(layout.Row), data.Patterns[1][0].(layout.Row)
	if first[0].MODPeriod != 856 || second[0].MODPeriod != 428 || first[0].Instrument != 1 || first[0].MODEffect != 0xf03 || first[2].MODEffect != 0xd00 || first[2].What.HasNote() {
		t.Fatalf("incorrect KRIS track assignments: %+v, %+v",
			first,
			second)
	}

	cycles := func(frames []mixing.StereoFrame) int {
		var count int
		for frame := 1; frame < len(frames); frame++ {
			if frames[frame-1][0] <= 0 && frames[frame][0] > 0 {
				count++
			}
		}

		return count
	}

	frames := dsmRender(t, data, 6)
	middle := len(frames) / 2
	low, high := cycles(frames[:middle]), cycles(frames[middle:])
	if low < 14 || low > 16 || high < 2*low-2 || high > 2*low+2 {
		t.Fatalf("expected a rendered octave across orders, got %d then %d cycles",
			low,
			high)
	}
}

func TestChipTrackerTrackBounds(t *testing.T) {
	raw := krisFixture()
	copy(raw[958:], []byte{2, 0x80, 2, 12, 2, 127, 255, 0})
	last := append([]byte(nil), raw[1984+2*256:1984+3*256]...)
	copy(last[252:], []byte{0x60, 31, 0x0c, 48})
	bank := raw[len(raw)-16:]
	raw = append(raw[:len(raw)-16:len(raw)-16], make([]byte, (255-4)*256)...)
	raw = append(raw, last...)
	raw = append(raw, bank...)
	loaded, err := ChipTracker(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	row := data.Patterns[0][0].(layout.Row)
	for lane, want := range []uint16{856, 214, 113, 428} {
		if row[lane].MODPeriod != want {
			t.Fatalf("lane %d: got period %d, want %d",
				lane,
				row[lane].MODPeriod,
				want)
		}
	}

	cell := data.Patterns[0][63].(layout.Row)[3]
	if cell.Instrument != 31 || cell.Volume != 48 || cell.MODPeriod != 428 {
		t.Fatalf("lost last event of KRIS track 255: %+v", cell)
	}
}

func TestChipTrackerSampleBank(t *testing.T) {
	raw := krisFixture()
	raw[52+19] = 2
	copy(raw[52+22:], []byte{0xff, 0xff, 0xff, 0xff})
	copy(raw[82:], "tail")
	copy(raw[82+22:], []byte{0, 3, 5, 33, 0, 1, 0, 2})
	withWaves := append(bytes.Clone(raw[:1984]), bytes.Repeat([]byte{0xff}, 3*64)...)
	withWaves = append(withWaves, raw[1984:]...)
	withWaves = append(withWaves, 128, 0, 32, 64, 96, 127)
	loaded, err := ChipTracker(bytes.NewReader(withWaves), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	if len(data.Instruments) != 31 || data.Instruments[0].Static.Name != "square" || data.Instruments[1].Static.Name != "Synthetic" {
		t.Fatal("wrong KRIS sample slots")
	}

	tail := data.Instruments[2]
	pcm := tail.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
	if pos, wrapped := pcm.SustainLoop.CalcPos(6, 6); !wrapped || pos != 2 || tail.SampleRate != 8651 || tail.Static.Volume != 33 || pcm.Sample.Length() != 6 {
		t.Fatal("wrong KRIS sample length, loop, volume or finetune")
	}

	frame, err := pcm.Sample.Read()
	if err != nil || frame.Get(0) != -1 {
		t.Fatal("incorrect signed sample after KRIS tracks and synthetic slot")
	}

	control, err := ChipTracker(bytes.NewReader(krisFixture()), nil)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(dsmRender(t, data, 6), dsmRender(t, control, 6)) {
		t.Fatal("reserved KRIS waveforms shifted track or sample playback")
	}
}

func TestChipTrackerRejectsMalformed(t *testing.T) {
	raw := krisFixture()
	for _, end := range []int{955, 957, 1983, 1984 + 4*256 - 1, len(raw) - 1} {
		if _, err := ChipTracker(bytes.NewReader(raw[:end]), nil); err == nil {
			t.Fatalf("accepted KRIS truncated at %d", end)
		}
	}

	const event = 1984 + 2*256
	for offset, value := range map[int]byte{952: 'X', 956: 0, 957: 128, 958: 255, event: 0x61, event + 1: 32, event + 2: 16, event + 252: 0xa0} {
		bad := bytes.Clone(raw)
		bad[offset] = value
		if _, err := ChipTracker(bytes.NewReader(bad), nil); err == nil {
			t.Fatalf("accepted malformed KRIS at %d", offset)
		}
	}

	for slot := range 31 {
		start := 22 + slot*30
		raw[start], raw[start+24], raw[start+25] = 'X', 16, 65
	}

	if _, err := ChipTracker(bytes.NewReader(raw), nil); err == nil {
		t.Fatal("accepted invalid KRIS sample bank")
	}
}
