package load

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

func TestDMFUnpack(t *testing.T) {
	packed := []byte{0x80, 0x41, 0xfc, 0xc0, 0x06}
	want := []byte{32, 95, 62, 254}
	decoded, err := dmfUnpack(packed, len(want))
	if err != nil || !bytes.Equal(decoded, want) {
		t.Fatalf("decoded %x, want %x: %v",
			decoded,
			want,
			err)
	}

	const tree = 0x180 | 0x180<<9 | 5<<18 | 7<<27 | 11<<36
	nested := binary.LittleEndian.AppendUint64(nil, tree|4<<48|3<<51)
	if decoded, err := dmfUnpack(nested, 3); err != nil || !bytes.Equal(decoded, []byte{5, 12, 0}) {
		t.Fatalf("nested tree: %x, %v",
			decoded,
			err)
	}

	for _, invalid := range [][]byte{nil, {0, 0}, {128, 0}, packed[:3], packed[:4], bytes.Repeat([]byte{255}, 300)} {
		if _, err := dmfUnpack(invalid, len(want)); err == nil {
			t.Fatalf("accepted invalid packed data of size %d", len(invalid))
		}
	}

	if _, err := dmfUnpack(packed, 1<<30); err == nil {
		t.Fatal("accepted excessive expansion")
	}
}

func dmfFixture(version byte) []byte {
	raw := make([]byte, 66)
	copy(raw, "DDMF")
	raw[4] = version
	copy(raw[5:], "XTRACKERClock test   ")
	add := func(id string, chunk []byte) {
		size := len(chunk)
		if id == "SEQU" && (version == 3 || version == 4) {
			size -= 2 * int(version-2)
		}

		raw = append(raw, id...)
		raw = binary.LittleEndian.AppendUint32(raw, uint32(size))
		raw = append(raw, chunk...)
	}

	var sequence []byte
	if version >= 3 {
		sequence = append(sequence, 1, 0)
	}

	if version >= 4 {
		sequence = append(sequence, 2, 0)
	}

	add("SEQU", append(sequence, 1, 0, 0, 0, 0, 0))
	add("CMSG", []byte{0, 'x', 'y'})
	patterns := []byte{2, 0, 1}
	addPattern := func(beat byte, events ...byte) {
		patterns = append(patterns, 1, beat)
		if version < 3 {
			patterns = append(patterns, 0)
		}

		patterns = append(patterns, 3, 0)
		patterns = binary.LittleEndian.AppendUint32(patterns, uint32(len(events)))
		patterns = append(patterns, events...)
	}

	addPattern(0x30, 0, 0x40, 1, 1, 31, 0, 4, 0x18, 0x26, 0xa9, 6, 33, 7, 128)
	if version >= 6 {
		addPattern(0x40, 0x82, 1, 120, 0xf0, 1, 1, 37, 255, 0, 0x20, 255)
	} else {
		addPattern(0, 0x81, 1, 31, 0xf0, 1, 1, 37, 255, 0, 0x20, 255)
	}

	add("PATT", patterns)
	bank := []byte{2}
	for _, flags := range []byte{5, 3} {
		if version == 1 {
			bank = append(bank, make([]byte, 30)...)
		} else {
			bank = append(bank, 3, 'P', 'C', 'M')
		}

		bank = append(bank, 4, 0, 0, 0, 0, 0, 0, 0, 4, 0, 0, 0, 0xab, 0x20, 0, flags)
		if version >= 8 {
			bank = append(bank, "wave    "...)
		}

		bank = append(bank, 0, 0)
		if version > 1 {
			bank = append(bank, 0, 0, 0, 0)
		}
	}

	add("SMPI", bank)
	add("SMPD", []byte{5, 0, 0, 0, 0x80, 0x41, 0xfc, 0xc0, 6, 4, 0, 0, 0, 0, 0xc0, 0, 0x40})
	return append(raw, "ENDE"...)
}

func TestXTracker(t *testing.T) {
	loaded, err := XTracker(bytes.NewReader(dmfFixture(8)), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	if data.Name != "Clock test" || data.InitialTempo != 6 || data.InitialBPM != 120 || data.RestartOrder != 1 || len(data.OrderList) != 3 || len(data.Patterns) != 3 {
		t.Fatal("incorrect X-Tracker sequence or defaults")
	}

	first := data.Patterns[0][0].(layout.Row)
	if first[0].Command != 'T'-'@' || first[0].Info != 240 || first[1].Command != 'A'-'@' || first[1].Info != 12 || first[1].Note != 0x40 || first[1].Instrument != 1 || first[1].Volume != 64 {
		t.Fatalf("incorrect first row: %+v", first)
	}

	if data.Patterns[0][1].(layout.Row)[1].What != 0 || data.Patterns[0][2].(layout.Row)[1].Note != 0xfe {
		t.Fatal("incorrect packed row or note cut")
	}

	next := data.Patterns[1][0].(layout.Row)
	if next[0].Info != 255 || next[1].Info != 17 || next[1].Note != 0x40 || data.Patterns[2][0].(layout.Row)[0].HasCommand() {
		t.Fatal("tempo or retrigger state lost across orders")
	}

	tickMode := data.Patterns[1][1].(layout.Row)
	delay := data.Patterns[1][2].(layout.Row)
	if tickMode[0].Info != 240 || tickMode[1].Info != 12 || delay[0].Info != 0xe1 || delay[1].Command != 'G'-'@' || delay[1].Info != 3 || delay[1].Note != 0x44 || delay[2].Info != 0x66 {
		t.Fatalf("incorrect tick mode, delay or queued note: %+v", delay)
	}

	last := data.Patterns[2][2].(layout.Row)
	if jump := last[len(last)-1]; jump.Command != 'B'-'@' || jump.Info != 1 {
		t.Fatal("missing loop-end jump")
	}

	if frames := amfPlayRow(t, data, 12); frames != 6000 {
		t.Fatalf("120 BPM at four rows per beat: got %d frames", frames)
	}

	for number, want := range [][]float32{{32.0 / 128, 95.0 / 128, 62.0 / 128, -2.0 / 128}, {-0.5, 0.5}} {
		inst := data.Instruments[number]
		pcm := inst.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
		if pos, wrapped := pcm.SustainLoop.CalcPos(len(want), len(want)); pos != 0 || !wrapped || pcm.Sample.Length() != len(want) || inst.Static.Name != "PCM" || inst.Static.Volume != 64 {
			t.Fatalf("incorrect sample %d header or loop", number)
		}

		for _, expected := range want {
			frame, err := pcm.Sample.Read()
			if err != nil || float32(frame.Get(0)) != expected {
				t.Fatalf("sample %d: got %v, want %v",
					number,
					frame.Get(0),
					expected)
			}
		}
	}
}

func TestXTrackerVersions(t *testing.T) {
	for version := byte(1); version <= 10; version++ {
		loaded, err := XTracker(bytes.NewReader(dmfFixture(version)), nil)
		if err != nil {
			t.Fatalf("version %d: %v",
				version,
				err)
		}

		if loaded.NumInstruments() != 2 || len(loaded.GetOrderList()) != 3 {
			t.Fatalf("version %d: sequence or sample count", version)
		}
	}
}

func TestXTrackerLongPattern(t *testing.T) {
	raw := make([]byte, 66)
	copy(raw, "DDMF\x08")
	raw = append(raw, "SEQU"...)
	raw = append(raw, 6, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	raw = append(raw, "PATT"...)
	raw = append(raw, 19, 0, 0, 0, 1, 0, 1, 1, 0x40, 1, 1, 8, 0, 0, 0)
	raw = append(raw, 0x80, 255, 0x80, 255, 0, 0x60, 1, 37)
	loaded, err := XTracker(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	if len(data.OrderList) != 2 || len(data.Patterns[0]) != 256 || len(data.Patterns[1]) != 1 || data.Patterns[1][0].(layout.Row)[1].Note != 0x40 {
		t.Fatal("lost row 256 at the player pattern boundary")
	}

	raw[len(raw)-3] = 0x7e
	if _, err := XTracker(bytes.NewReader(raw), nil); err == nil {
		t.Fatal("accepted truncated channel packet in a complete chunk")
	}
}

func TestXTrackerRejects(t *testing.T) {
	raw := dmfFixture(8)
	for _, end := range []int{65, 67, 74, len(raw) - 5, len(raw) - 1} {
		if _, err := XTracker(bytes.NewReader(raw[:end]), nil); err == nil {
			t.Fatalf("accepted truncated X-Tracker at %d", end)
		}
	}

	for _, offset := range []int{4, 70, 78, bytes.Index(raw, []byte("PATT")) + 15, bytes.Index(raw, []byte("SMPI")) + 12, bytes.Index(raw, []byte("SMPD")) + 8} {
		invalid := bytes.Clone(raw)
		binary.LittleEndian.PutUint32(invalid[offset:], 0xffffffff)
		if _, err := XTracker(bytes.NewReader(invalid), nil); err == nil {
			t.Fatalf("accepted corrupt field at %d", offset)
		}
	}
}

func TestAMFDMFCollisions(t *testing.T) {
	asylum := make([]byte, 38+256+64*37+2048)
	copy(asylum, "ASYLUM Music Format V1.0\x00")
	copy(asylum[32:], []byte{6, 125, 0, 1, 1})
	readers := []func(io.Reader, []feature.Feature) (song.Data, error){Asylum, DSMI, XTracker}
	for _, test := range []struct {
		name   string
		raw    []byte
		reader int
	}{
		{"ASYLUM", asylum, 0},
		{"DSMI", dsmiFixture(14, false, false), 1},
		{"compact", dsmiFixture(14, true, false), 1},
		{"X-Tracker", dmfFixture(8), 2},
	} {
		for number, load := range readers {
			if _, err := load(bytes.NewReader(test.raw), nil); (err == nil) != (number == test.reader) {
				t.Fatalf("%s with reader %d: %v",
					test.name,
					number,
					err)
			}
		}
	}
}
