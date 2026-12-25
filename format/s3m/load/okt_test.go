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

func oktFixture() []byte {
	raw := []byte("OKTASONG")
	chunk := func(tag string, data []byte) {
		raw = append(raw, tag...)
		raw = binary.BigEndian.AppendUint32(raw, uint32(len(data)))
		raw = append(raw, data...)
	}

	chunk("SLEN", []byte{0, 2})
	chunk("PATT", []byte{1, 0, 99})
	chunk("PBOD", append([]byte{0, 1}, make([]byte, 24)...))
	chunk("JUNK", []byte{0})
	chunk("SBOD", []byte{32, 32, 64, 64, 192, 192, 32, 32})
	block := make([]byte, 2+3*24)
	block[1] = 3
	copy(block[2:], []byte{36, 1, 31, 16, 0, 0, 31, 48, 13, 1, 28, 3})
	copy(block[26:], []byte{0, 0, 31, 0x52, 0, 0, 0, 0, 0, 0, 31, 0x63})
	copy(block[50:], []byte{1, 0, 0, 0, 0, 0, 0, 0, 13, 1, 27, 0})
	chunk("PBOD", block)
	chunk("CMOD", []byte{0, 1, 0, 0, 0, 0, 0, 1})
	chunk("PLEN", []byte{0, 2})
	chunk("SPEE", []byte{0, 5})
	headers := make([]byte, 64)
	headers[31] = 1
	copy(headers[32:], "mixed")
	copy(headers[52:], []byte{0, 0, 0, 9, 0, 1, 0, 2, 0, 32, 0, 2})
	chunk("SAMP", headers)
	return raw
}

func TestOktalyzer(t *testing.T) {
	loaded, err := Oktalyzer(bytes.NewReader(oktFixture()), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	if data.NumChannels != 6 || data.InitialTempo != 5 || data.InitialBPM != 125 || !slices.Equal(data.OrderList, []index.Pattern{1, 0}) || len(data.Patterns[0]) != 1 || len(data.Patterns[1]) != 3 {
		t.Fatal("incorrect OKT channel count, speed, orders or pattern lengths")
	}

	for lane, want := range []byte{64, 64, 192, 192, 64, 64} {
		if data.ChannelSettings[lane].InitialPanning != panning.FromMOD(want) {
			t.Fatalf("unexpected pan on OKT channel %d", lane)
		}
	}

	first := data.Patterns[1][0].(layout.Row)
	second := data.Patterns[1][1].(layout.Row)
	last := data.Patterns[1][2].(layout.Row)
	if first[0].Instrument != 38 || first[0].Note != 0x59 || first[0].Volume != 64 || first[2].Instrument != 2 || first[2].Note != 0x40 || last[0].Note != 0xfe || last[2].Note != 0xfe {
		t.Fatal("incorrect OKT mixed sample selection, pitch cap or release")
	}

	for lane := range 2 {
		if first[lane].Command != 'M'-'@' || first[lane].Info != 48 || second[lane].Command != 'N'-'@' || second[lane].Info != 0x20 || second[2].Info != 0xf3 {
			t.Fatal("OKT paired volume priority or slide conversion")
		}
	}

	pcm := data.Instruments[1].Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
	oneShot := data.Instruments[37].Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
	repeat, ok := pcm.SustainLoop.(*loop.Normal)
	if !ok || repeat.Begin != 2 || repeat.End != 6 || oneShot.SustainLoop.Enabled() || pcm.Sample.Length() != 8 || oneShot.Sample.Length() != 8 || data.Instruments[1].SampleRate != 8287 {
		t.Fatal("OKT mixed sample must loop only on raw channels")
	}

	if frames := amfPlayRow(t, data, 3); frames != 2880 {
		t.Fatalf("OKT row rendered %d frames", frames)
	}
}

func TestOktalyzerPairedTiming(t *testing.T) {
	raw := oktFixture()
	block := raw[bytes.LastIndex(raw, []byte("PBOD"))+10:]
	copy(block[2:], []byte{28, 4})
	clear(block[10:12])
	loaded, err := Oktalyzer(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	row := loaded.(*layout.Song).Patterns[1][0].(*ultRow)
	if row.extra[0].other != 'M' || row.extra[0].param != 48 || row.Row[1].Info != 48 {
		t.Fatal("OKT speed command displaced the paired volume change")
	}

	if frames := amfPlayRow(t, loaded, 4); frames != 3840 {
		t.Fatalf("OKT shared volume displaced the speed change: %d frames", frames)
	}
}

func TestOktalyzerOrderMarkers(t *testing.T) {
	for _, orders := range [][2]byte{{254, 1}, {1, 255}, {254, 254}, {254, 255}, {255, 1}} {
		raw := oktFixture()
		copy(raw[bytes.Index(raw, []byte("PATT"))+8:], orders[:])
		loaded, err := Oktalyzer(bytes.NewReader(raw), nil)
		if orders[0] == 255 || orders[1] >= 254 && orders[0] == 254 {
			if err == nil {
				t.Fatalf("accepted unplayable OKT orders %v", orders)
			}

			continue
		}

		if err != nil {
			t.Fatal(err)
		}

		if frames := amfPlayRow(t, loaded, 3); frames != 2880 {
			t.Fatalf("OKT orders %v rendered %d frames", orders, frames)
		}
	}
}

func TestOktalyzerReject(t *testing.T) {
	mod := make([]byte, 1084+2048)
	copy(mod[1080:], "OKTA")
	raw := oktFixture()
	for _, bad := range [][]byte{mod, raw[:len(raw)-1], []byte("OKTASONGCMOD\xff\xff\xff\xff")} {
		if _, err := Oktalyzer(bytes.NewReader(bad), nil); err == nil {
			t.Fatal("accepted MOD or broken OKT chunk")
		}
	}

	for _, tag := range []string{"CMOD", "SBOD", "PBOD", "PLEN"} {
		bad := slices.Clone(raw)
		copy(bad[bytes.Index(raw, []byte(tag)):], "MISS")
		if _, err := Oktalyzer(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("accepted OKT with missing %s", tag)
		}
	}
}
