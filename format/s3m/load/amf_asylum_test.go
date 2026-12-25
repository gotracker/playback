package load

import (
	"bytes"
	"testing"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/instrument"
)

func TestAsylumPattern(t *testing.T) {
	raw := make([]byte, 2049)
	copy(raw[2044:], []byte{48, 64, 0x0f, 3, 0x81})
	reader := bytes.NewReader(raw)
	pattern, err := asylumPattern(reader)
	if err != nil {
		t.Fatal(err)
	}

	last := pattern[63].(layout.Row)[7]
	if last.Note != 0x40 || last.Instrument != 64 || last.MODEffect != 0xf03 || reader.Len() != 1 {
		t.Fatalf("unexpected final event or pattern size: %+v", last)
	}

	if _, err := asylumPattern(bytes.NewReader(raw[:2047])); err == nil {
		t.Fatal("accepted partial pattern")
	}
}

func TestAsylum(t *testing.T) {
	const patterns = 38 + 256 + 64*37
	raw := make([]byte, patterns+4096)
	copy(raw, "ASYLUM Music Format V1.0\x00")
	copy(raw[32:], []byte{5, 140, 2, 2, 2, 1, 1, 0})
	bank := raw[38+256:]
	bank[25] = 3
	copy(bank[37:], "lead")
	copy(bank[37+22:], []byte{0, 64, 12, 6, 0, 0, 0, 1, 0, 0, 0, 5})
	copy(raw[patterns+2048:], []byte{36, 2, 0x0f, 3, 0, 0, 0x0c, 32})
	raw = append(raw, 0, 0, 0, 96, 80, 64, 0, 128, 160)
	loaded, err := Asylum(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	if data.NumChannels != 8 || data.InitialTempo != 5 || data.InitialBPM != 140 || data.RestartOrder != 1 || data.OrderList[0] != 1 || len(data.OrderList) != 2 {
		t.Fatal("incorrect ASYLUM sequence or defaults")
	}

	row := data.Patterns[1][0].(layout.Row)
	if row[0].Note != 0x30 || row[0].Instrument != 2 || row[0].Command != 1 || row[0].Info != 3 || row[1].Volume != 32 {
		t.Fatalf("wrong ASYLUM row: %+v", row)
	}

	lead := data.Instruments[1]
	pcm := lead.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
	if pos, wrapped := pcm.SustainLoop.CalcPos(6, 6); !wrapped || pos != 1 || lead.Static.Name != "lead" || lead.SampleRate != 16726 || pcm.Sample.Length() != 6 {
		t.Fatal("incorrect ASYLUM sample header or loop")
	}

	amfPlayRow(t, data, 3)
	for _, value := range []int8{96, 80, 64, 0, -128, -96} {
		frame, err := pcm.Sample.Read()
		if err != nil || float32(frame.Get(0)) != float32(value)/128 {
			t.Fatalf("incorrect signed ASYLUM sample for value %d", value)
		}
	}

	for _, end := range []int{37, patterns - 1, patterns + 4095, len(raw) - 1} {
		if _, err := Asylum(bytes.NewReader(raw[:end]), nil); err == nil {
			t.Fatalf("accepted truncated ASYLUM at %d", end)
		}
	}

	raw[34] = 65
	if _, err := Asylum(bytes.NewReader(raw), nil); err == nil {
		t.Fatal("accepted more than 64 sample slots")
	}
}
