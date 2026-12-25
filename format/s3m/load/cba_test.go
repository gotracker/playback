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

func cbaFixture() []byte {
	const channels = 32
	raw := make([]byte, 332+2*48+2*64*channels*5)
	copy(raw, "CBA\xf9CBA title   ")
	copy(raw[36:], []byte{0x1a, 3, 0, channels, 1, 4, 2, 5, 110})
	raw[45], raw[46], raw[76] = 0, 64, 128
	copy(raw[77:], []byte{1, 0xfe, 0, 0xff})
	first := raw[332:]
	copy(first, "12345678901234567890123456789012")
	first[32], first[33], first[36], first[40], first[44] = 8, 55, 8, 1, 8
	binary.LittleEndian.PutUint16(first[34:], 11025)
	second := first[48:]
	second[33], second[36] = 64, 4
	binary.LittleEndian.PutUint16(second[34:], 8363)
	events := second[48:]
	copy(events, []byte{2, 1, 1, 1, 0x37, 0, 0xff, 255, 0x18, 0x94})
	copy(events[10:], []byte{1, 96, 0, 0x10, 32, 0, 0, 0, 0x0f, 99, 2, 0, 0, 0x15, 3})
	copy(events[25:], []byte{0, 0, 0, 0x1b, 0, 0, 0, 0, 0x1a, 15})
	start := events[64*channels*5:]
	copy(start, []byte{0, 0, 0, 0x20, 150})
	copy(start[(channels-1)*5:], []byte{1, 49, 49, 0x1f, 3})
	raw = append(raw, 64, 0, 0, 0, 128, 0, 0, 0, 32, 32, 128, 64)
	return append(raw, 'a', '\r', '\n')
}

func TestCBAPlayback(t *testing.T) {
	loaded, err := CBA(bytes.NewReader(cbaFixture()), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	if data.Name != "CBA title" || data.NumChannels != 32 || data.InitialTempo != 5 || data.InitialBPM != 110 || !slices.Equal(data.OrderList, []index.Pattern{1, 0xfe, 0}) {
		t.Fatal("CBA header or order markers")
	}

	for lane, expected := range map[int]byte{0: 0, 1: 128, 31: 255} {
		if data.ChannelSettings[lane].InitialPanning != panning.FromMOD(expected) {
			t.Fatalf("CBA pan on channel %d", lane)
		}
	}

	last := data.Patterns[1][0].(layout.Row)[31]
	if last.Note != 0x40 || last.Instrument != 1 || last.Volume != 48 || last.Channel() != 31 || last.Command != 'A'-'@' || last.Info != 3 {
		t.Fatalf("CBA note and speed: %+v", last)
	}

	row := data.Patterns[0][0].(layout.Row)
	if !row[0].HasVolume() || row[0].Volume != 0 || row[0].Note != 0 || row[1].Note != 0xfe || row[1].Volume != 64 || row[2].Note != 0x7b || row[3].HasCommand() || row[4].Note != 0xff || row[5].Note != 0xfe {
		t.Fatal("CBA endpoint notes, cuts, volume, sync or instrument-only event")
	}

	for lane, pair := range map[int][2]byte{0: {'J', 0x37}, 1: {'Q', 0x94}, 2: {'F', 0xff}, 4: {'S', 0xb3}, 6: {'D', 0xfe}} {
		if row[lane].Command != pair[0]-'@' || byte(row[lane].Info) != pair[1] {
			t.Fatalf("CBA effect: %+v", row[lane])
		}
	}

	first := data.Instruments[0]
	pcm := first.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
	repeat := pcm.SustainLoop.(*loop.Normal)
	if first.SampleRate != 11025 || first.Static.Volume != 55 || len(first.Static.Name) != 32 || pcm.Sample.Length() != 8 || repeat.Begin != 1 || repeat.End != 8 {
		t.Fatal("CBA tuning, sample name, volume or loop")
	}

	second := data.Instruments[1].Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
	for _, expected := range []float32{0.25, 0.5, -0.5, 0} {
		if frame, err := second.Sample.Read(); err != nil || float32(frame.Get(0)) != expected {
			t.Fatalf("CBA delta PCM: expected %g", expected)
		}
	}

	if frames := amfPlayRow(t, data, 3); frames != 2400 {
		t.Fatalf("CBA row lasted %d frames", frames)
	}
}

func TestCBAReject(t *testing.T) {
	raw := cbaFixture()
	for _, end := range []int{331, 427, len(raw) - 16, len(raw) - 4, len(raw) - 1} {
		if _, err := CBA(bytes.NewReader(raw[:end]), nil); err == nil {
			t.Fatalf("accepted truncated CBA at %d", end)
		}
	}

	for _, change := range [][2]int{{3, 0}, {36, 0}, {39, 0}, {39, 33}, {41, 0}, {43, 0}, {44, 31}, {77, 2}, {332 + 39, 255}, {332 + 44, 9}} {
		bad := slices.Clone(raw)
		bad[change[0]] = byte(change[1])
		if _, err := CBA(bytes.NewReader(bad), nil); err == nil {
			t.Fatalf("accepted invalid CBA field %v", change)
		}
	}
}
