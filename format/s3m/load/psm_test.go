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
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/voice/loop"
)

func masiFixture(sinaria bool) []byte {
	first, second, pitch := "P7  ", "P12 ", byte(0x40)
	if sinaria {
		first, second, pitch = "PATT1000", "PATT12  ", 25
	}

	playlist := func(speed, bpm, pan byte, ids ...string) []byte {
		ops := []byte{byte(len(ids) + 4), 0, 7, speed, 8, bpm, 13, 1, pan, 0}
		for _, id := range ids {
			ops = append(ops, 1)
			ops = append(ops, id...)
		}

		ops = append(ops, 4, 4, 0, 0)
		chunk := append([]byte("MAINSONG \x01\x02"), dsmTestChunk("OPLH", ops)...)
		return dsmTestChunk("SONG", chunk)
	}

	pattern := func(id string, slot byte) []byte {
		body := append(make([]byte, 4), id...)
		body = append(body, 4, 0, 6, 0, 0xc0, 1, pitch, slot, 2, 0, 0, 0, 2, 0)
		binary.LittleEndian.PutUint32(body, uint32(len(body)))
		return dsmTestChunk("PBOD", body)
	}

	sample := func(slot byte, name string, firstDelta byte) []byte {
		info := make([]byte, 96)
		info[0] = 0x80
		copy(info[9:], "INS0")
		if sinaria {
			copy(info[17:], name)
			info[56], info[58], info[62], info[66], info[73] = slot, 9, 1, 9, 95
			binary.LittleEndian.PutUint16(info[78:], 8363)
		} else {
			copy(info[13:], name)
			info[52], info[54], info[58], info[62], info[68] = slot, 9, 1, 8, 95
			binary.LittleEndian.PutUint32(info[73:], 8363)
		}

		return dsmTestChunk("DSMP", append(info, firstDelta, 32, 0, 0, 0, 128, 0, 0, 0))
	}

	raw := []byte("PSM \x00\x00\x00\x00FILE")
	raw = append(raw, dsmTestChunk("TITL", []byte("MASI test"))...)
	raw = append(raw, dsmTestChunk("SDFT", []byte("MAINSONG"))...)
	raw = append(raw, pattern(second, 0)...)
	raw = append(raw, sample(2, "lead", 32)...)
	raw = append(raw, playlist(6, 125, 127, first, second)...)
	raw = append(raw, pattern(first, 2)...)
	raw = append(raw, playlist(3, 144, 128, first, first, second)...)
	raw = append(raw, sample(0, "other", 0)...)
	binary.LittleEndian.PutUint32(raw[4:], uint32(len(raw)-12))
	return raw
}

func TestMASI(t *testing.T) {
	old := psm16Fixture()
	if _, err := MASI(bytes.NewReader(old), nil); err == nil {
		t.Fatal("new PSM reader accepted PSM16")
	}

	control, err := PSM16(bytes.NewReader(old), nil)
	if err != nil {
		t.Fatal(err)
	}

	want := dsmRender(t, control, 3)
	for _, sinaria := range []bool{false, true} {
		raw := masiFixture(sinaria)
		if _, err := PSM16(bytes.NewReader(raw), nil); err == nil {
			t.Fatal("PSM16 reader accepted a new PSM file")
		}

		main, err := MASI(bytes.NewReader(raw), nil)
		if err != nil {
			t.Fatal(err)
		}

		alternate, err := MASI(bytes.NewReader(raw), []feature.Feature{feature.Sequence{Index: 1}})
		if err != nil {
			t.Fatal(err)
		}

		first, second := main.(*layout.Song), alternate.(*layout.Song)
		shared := index.Pattern(7)
		if sinaria {
			shared = 0
		}

		if first.Name != "MASI test" || !slices.Equal(first.OrderList, []index.Pattern{shared, 12}) || !slices.Equal(second.OrderList, []index.Pattern{shared, shared, 12}) || first.RestartOrder != 1 || second.RestartOrder != 1 {
			t.Fatal("incorrect playlist, pattern ID or restart")
		}

		if first.InitialTempo != 6 || first.InitialBPM != 125 || second.InitialTempo != 3 || second.InitialBPM != 144 || first.ChannelSettings[1].InitialPanning != panning.FromMOD(255) || second.ChannelSettings[1].InitialPanning != panning.FromMOD(0) {
			t.Fatal("MASI playlist defaults leaked between subsongs")
		}

		for _, data := range []*layout.Song{first, second} {
			cell := data.Patterns[shared][0].(layout.Row)[1]
			other := data.Patterns[12][0].(layout.Row)[1]
			if cell.Note != 0x40 || cell.Instrument != 3 || cell.HasCommand() || other.Instrument != 1 || len(data.Instruments) != 3 || data.Instruments[0].Static.Name != "other" || data.Instruments[2].Static.Name != "lead" {
				t.Fatal("shared pattern or sparse sample reference changed")
			}
		}

		if !slices.Equal(dsmRender(t, first, 3), want) {
			t.Fatal("MASI lead sample differs from PSM16 control")
		}

		left := dsmRender(t, second, 3)
		if len(left) >= len(want) {
			t.Fatal("subsong tempo did not affect playback")
		}

		var balance float64
		for _, frame := range left {
			balance += float64(frame[0]*frame[0] - frame[1]*frame[1])
		}

		if balance <= 0 {
			t.Fatal("second subsong did not pan the shared pattern left")
		}
	}
}

func TestMASIInvalid(t *testing.T) {
	raw := masiFixture(false)
	for _, selection := range []int{-1, 2} {
		if _, err := MASI(bytes.NewReader(raw), []feature.Feature{feature.Sequence{Index: selection}}); err == nil {
			t.Errorf("accepted absent subsong %d", selection)
		}
	}

	pattern := bytes.Index(raw, []byte("PBOD")) + 8
	sample := bytes.Index(raw, []byte("DSMP")) + 8
	compression := bytes.Index(raw, []byte("MAINSONG ")) + 9
	for _, offset := range []int{3, 4, 8, 16, bytes.Index(raw, []byte("MAINSONG")), compression, pattern, pattern + 4, pattern + 10, pattern + 15, sample + 52, sample + 54} {
		bad := slices.Clone(raw)
		bad[offset] = 0xff
		if _, err := MASI(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("accepted invalid new PSM field at %d", offset)
		}
	}

	missing := bytes.Replace(raw, []byte("P12 "), []byte("P13 "), 1)
	if _, err := MASI(bytes.NewReader(missing), nil); err == nil {
		t.Fatal("accepted missing PBOD")
	}

	if _, err := MASI(bytes.NewReader(raw[:len(raw)-1]), nil); err == nil {
		t.Fatal("accepted truncated MASI sample")
	}
}

func TestMASIPlaylist(t *testing.T) {
	var list psmPlaylist
	input := []byte{7, 0, 7, 3, 8, 144, 1, 'P', '7', ' ', ' ', 13, 1, 128, 0, 1, 'P', '1', '2', ' ', 14, 0, 127, 4, 4, 0, 0}
	if err := list.opcodes(input); err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(list.orders, []int{7, 12}) || list.restart != 1 || list.speed != 3 || list.bpm != 144 || list.pan[1] != panning.FromMOD(0) || list.level[0] != 32 {
		t.Fatal("incorrect OPLH command indexing or playback settings")
	}

	for _, damaged := range [][]byte{{1}, {1, 0, 1, 'P', 'A', 'T', 'T'}, {1, 0, 13, 1}, {1, 0, 9}, {1, 0, 12, 0, 255, 0, 0, 2, 0}} {
		var invalid psmPlaylist
		if err := invalid.opcodes(damaged); err == nil {
			t.Errorf("accepted malformed OPLH %x", damaged)
		}
	}
}

func psm16Fixture() []byte {
	raw := make([]byte, 437)
	copy(raw, "PSM\xfeOld control")
	copy(raw[63:], []byte{0x1a, 0, 0x10, 0, 6, 125, 64})
	copy(raw[70:], []byte{2, 0, 2, 0, 2, 0, 2, 0, 1, 0, 2, 0})
	put := binary.LittleEndian.PutUint32
	put(raw[82:], 343)
	put(raw[86:], 320)
	put(raw[90:], 368)
	put(raw[94:], 160)
	put(raw[102:], 32)
	copy(raw[156:], "PSAH")
	copy(raw[160+13:], "lead")
	put(raw[160+37:], 428)
	copy(raw[160+45:], []byte{3, 0, 0x80, 9})
	put(raw[160+52:], 1)
	put(raw[160+56:], 9)
	copy(raw[160+60:], []byte{0x70, 48, 0xab, 0x20})
	copy(raw[224+13:], "other")
	put(raw[224+37:], 300)
	copy(raw[224+45:], []byte{1, 0, 0xac, 8})
	put(raw[224+56:], 4)
	copy(raw[224+60:], []byte{0x70, 64, 0xab, 0x20})
	copy(raw[300:], []byte{0, 64, 0, 128, 0, 192, 0, 255})
	copy(raw[316:], "PPAN\x0f\x00")
	copy(raw[339:], "PORD\x01\x00")
	copy(raw[364:], "PPAT")
	copy(raw[368:], []byte{9, 0, 2, 2, 0x80, 25, 1, 0, 0})
	copy(raw[384:], []byte{16, 0, 4, 2, 0xa1, 25, 3, 0x3c, 3, 0, 0x20, 0x3d, 144, 0, 0, 0})
	copy(raw[428:], []byte{32, 32, 0, 0, 0, 128, 0, 0, 0})
	return raw
}

func TestPSM16HighPattern(t *testing.T) {
	raw := psm16Fixture()
	control, err := PSM16(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	for _, number := range []byte{254, 255} {
		raw[343] = number
		if _, err := PSM16(bytes.NewReader(raw), nil); err == nil {
			t.Errorf("accepted missing PSM16 pattern %d", number)
		}
	}

	raw[74], raw[343] = 255, 254
	raw = append(raw, "PPAT"...)
	binary.LittleEndian.PutUint32(raw[90:], uint32(len(raw)))
	binary.LittleEndian.PutUint32(raw[102:], 255*16)
	raw = append(raw, bytes.Repeat(raw[368:384], 254)...)
	raw = append(raw, raw[384:400]...)
	loaded, err := PSM16(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	orders := loaded.(*layout.Song).OrderList
	if orders[0] >= index.NextPattern || orders[1] != 0 || !slices.Equal(dsmRender(t, loaded, 3), dsmRender(t, control, 3)) {
		t.Fatalf("lost PSM16 pattern 254: orders %v", orders)
	}
}

func TestPSM16(t *testing.T) {
	raw := psm16Fixture()
	loaded, err := PSM16(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	if data.Name != "Old control" || data.NumChannels != 2 || !slices.Equal(data.OrderList, []index.Pattern{1, 0}) || len(data.Patterns[0]) != 2 || len(data.Patterns[1]) != 4 || len(data.Instruments) != 3 {
		t.Fatal("incorrect PSM16 offsets, pattern alignment or sample numbering")
	}

	first := data.Patterns[1][0].(layout.Row)[1]
	next := data.Patterns[1][1].(layout.Row)[0]
	if first.Note != 0x40 || first.Instrument != 3 || first.Command != 'A'-'@' || first.Info != 3 || next.Command != 'T'-'@' || next.Info != 144 || data.ChannelSettings[1].InitialPanning != 15 {
		t.Fatal("incorrect PSM16 packed events or panning")
	}

	pcm := data.Instruments[0].Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
	frame, err := pcm.Sample.Read()
	_, pingPong := pcm.SustainLoop.(*loop.PingPong)
	if err != nil || !pingPong || pcm.Sample.Length() != 4 || frame.Get(0) != -0.5 || data.Instruments[2].Static.Name != "lead" || data.Instruments[2].SampleRate != 8363 {
		t.Fatal("incorrect PSM16 sample offsets, encoding or loop mode")
	}

	control, err := DSIK(bytes.NewReader(dsikFixture(true)), nil)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(dsmRender(t, data, 3), dsmRender(t, control, 3)) {
		t.Fatal("PSM16 playback differs from the equivalent DSIK note")
	}

	for _, offset := range []int{3, 63, 64, 65, 66, 80, 82, 86, 90, 94, 160 + 37, 339, 368} {
		bad := slices.Clone(raw)
		bad[offset] = 0xff
		if _, err := PSM16(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("accepted invalid PSM16 field at %d", offset)
		}
	}

	if _, err := PSM16(bytes.NewReader(raw[:len(raw)-1]), nil); err == nil {
		t.Fatal("accepted truncated PSM16 sample")
	}
}

func TestPSMEvents(t *testing.T) {
	for _, test := range []struct {
		format psmFormat
		input  []byte
		slide  byte
	}{
		{psmOld, []byte{0xe0, 25, 3, 48, 0x28, 5, 7, 9, 0x21, 2, 8}, 0x80},
		{psmNew, []byte{0xf0, 0, 0x40, 2, 95, 0x29, 5, 7, 9, 0x10, 1, 2, 8}, 0x40},
		{psmSinaria, []byte{0xf0, 0, 25, 2, 95, 0x29, 5, 7, 9, 0x10, 1, 2, 8}, 0x80},
	} {
		pattern := importedPattern(1, 2)
		if err := test.format.events(pattern, test.input); err != nil {
			t.Fatal(err)
		}

		row := pattern[0].(layout.Row)
		if row[0].Note != 0x40 || row[0].Instrument != 3 || row[0].Volume != 48 || row[0].Command != 'O'-'@' || row[0].Info != 7 || row[1].Command != 'D'-'@' || byte(row[1].Info) != test.slide {
			t.Errorf("PSM variant %d: incorrect note, offset or following effect: %v",
				test.format,
				row)
		}

		if err := test.format.events(pattern, test.input[:6]); err == nil {
			t.Errorf("variant %d accepted incomplete sample offset", test.format)
		}
	}
}
