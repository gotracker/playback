package load

import (
	"bytes"
	"testing"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/instrument"
)

func unicFixture(magic string) []byte {
	data := make([]byte, 1084+768+256)
	copy(data, "Compact   ")
	copy(data[20:], "First")
	copy(data[40:], []byte{0, 0, 0, 64, 0, 48, 0, 0, 0, 16})
	copy(data[20+16*30:], "Lead   ")
	copy(data[40+16*30:], []byte{0, 1, 0, 64, 0, 64, 0, 12, 0, 40})
	data[950] = 1
	copy(data[1080:], magic)
	for row := range 15 {
		copy(data[1084+row*12:], []byte{0x41, 0x1f, 3})
	}

	copy(data[1084+765:], []byte{36, 0x10, 0x37})
	for index := range 128 {
		data[1084+768+index] = 64
		data[1084+768+128+index] = byte(128 + index)
	}

	return data
}

func TestUNICCompactPatterns(t *testing.T) {
	for _, magic := range []string{"UNIC", "M.K.", "\x00\x00\x00\x00"} {
		raw := unicFixture(magic)
		if !LooksLikeUNIC(raw[:1084]) || LooksLikeUNIC(raw[:1083]) || LooksLikeNoiseRunner(raw) {
			t.Fatalf("incorrect probe for %q", magic)
		}

		loaded, err := UNIC(bytes.NewReader(raw), nil)
		if err != nil {
			t.Fatal(err)
		}

		data := loaded.(*layout.Song)
		first := data.Patterns[0][0].(layout.Row)[0]
		last := data.Patterns[0][63].(layout.Row)[3]
		if data.Name != "Compact" || first.Instrument != 17 || first.MODPeriod != 856 || first.MODEffect != 0xf03 || first.Command != 1 || last.Instrument != 1 || last.MODPeriod != 113 || last.MODEffect != 0x037 || last.Command != 'J'-'@' {
			t.Fatalf("wrong UNIC events %+v / %+v",
				first,
				last)
		}

		amfPlayRow(t, data, 3)
		lead := data.Instruments[16]
		pcm := lead.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
		if pos, wrapped := pcm.SustainLoop.CalcPos(128, 128); !wrapped || pos != 48 || lead.SampleRate != 8280 || lead.Static.Name != "Lead" {
			t.Fatal("incorrect UNIC finetune, name or corrected double-word loop")
		}

		if frame, err := pcm.Sample.Read(); err != nil || frame.Get(0) != -1 {
			t.Fatal("incorrect UNIC sample bank offset")
		}

		firstPCM := data.Instruments[0].Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
		if pos, wrapped := firstPCM.SustainLoop.CalcPos(32, 128); !wrapped || pos != 0 {
			t.Fatal("applied ProTracker one-shot playback to UNIC")
		}
	}
}

func TestUNICOrdersAndLoops(t *testing.T) {
	raw := unicFixture("UNIC")
	raw[954] = 1
	raw[20+16*30+27] = 6
	copy(raw[1084+3:], []byte{0, 8, 0x80})
	raw = append(raw[:1084+768:1084+768], raw[1084:]...)
	loaded, err := UNIC(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	pcm := data.Instruments[16].Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
	if pos, wrapped := pcm.SustainLoop.CalcPos(92, 128); !wrapped || pos != 12 || len(data.Patterns) != 2 || len(data.OrderList) != 1 {
		t.Fatal("wrong ordinary word loop or spare pattern count")
	}

	if pan := data.Patterns[1][0].(layout.Row)[1]; pan.HasCommand() || pan.MODEffect != 0x880 {
		t.Fatal("UNIC panning effect changed playback")
	}

	raw[1084+768+765] = 37
	if _, err := UNIC(bytes.NewReader(raw), nil); err == nil {
		t.Fatal("accepted malformed entry in second pattern")
	}
}

func TestUNICRejectsAmbiguousMOD(t *testing.T) {
	raw := unicFixture("M.K.")
	ordinary := make([]byte, 1084+1024+256)
	copy(ordinary, raw[:1084])
	ordinary[40+16*30+1] = 0
	for index := range 16 {
		copy(ordinary[1084+12*index:], []byte{0x01, 0xac, 0x10, 0})
	}

	if _, err := MOD(bytes.NewReader(ordinary), nil); err != nil {
		t.Fatal(err)
	}

	if !LooksLikeUNIC(ordinary[:1084]) {
		t.Fatal("control must exercise the full layout check")
	}

	if _, err := UNIC(bytes.NewReader(ordinary), nil); err == nil {
		t.Fatal("claimed an ordinary MOD with plausible compact events")
	}

	for offset, value := range map[int]byte{
		0: 31, 20: 128, 41: 9, 43: 63, 44: 1, 45: 65, 47: 49, 51: 1, 77: 1,
		950: 0, 952: 128, 955: 1, 1080: 'Z',
	} {
		bad := bytes.Clone(raw)
		bad[offset] = value
		if LooksLikeUNIC(bad) {
			t.Errorf("accepted bad UNIC header at byte %d", offset)
		}
	}

	for _, entry := range [][3]byte{{0, 0x10, 0}, {37, 0x10, 0}, {0x41, 0x20, 0}, {0x81, 0, 0}, {1, 0x1b, 128}, {1, 0x1c, 81}, {1, 0x1d, 65}} {
		bad := bytes.Clone(raw)
		copy(bad[1084+765:], entry[:])
		if _, err := UNIC(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("accepted invalid or insufficient compact data: %v", entry)
		}
	}

	for _, size := range []int{1083, 1084 + 767, len(raw) - 1} {
		if _, err := UNIC(bytes.NewReader(raw[:size]), nil); err == nil {
			t.Errorf("accepted truncated file of %d bytes", size)
		}
	}

	for offset := 1084; offset < 1084+768; offset += 3 {
		raw[offset] &= 0x3f
		raw[offset+1] &= 15
	}

	if _, err := UNIC(bytes.NewReader(raw), nil); err == nil {
		t.Fatal("accepted notes without instruments")
	}
}
