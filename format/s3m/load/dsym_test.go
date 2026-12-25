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
)

func dsymTestBits(codes ...[2]int) []byte {
	var raw []byte
	var position int
	for _, code := range codes {
		for shift := range code[1] {
			if position%32 == 0 {
				raw = append(raw, 0, 0, 0, 0)
			}

			raw[position/8] |= byte(code[0]>>shift&1) << (position % 8)
			position++
		}
	}

	return raw
}

func dsymTestLiterals(data []byte) []byte {
	codes := [][2]int{{256, 9}}
	width := 9
	for number, value := range data {
		if number == 255 || number == 767 || number == 1791 || number == 3839 {
			width++
		}

		codes = append(codes, [2]int{int(value), width})
	}

	return dsymTestBits(append(codes, [2]int{257, width})...)
}

func TestDSymLZW(t *testing.T) {
	packed := dsymTestBits([2]int{65, 9}, [2]int{66, 9}, [2]int{258, 9}, [2]int{260, 9}, [2]int{256, 9}, [2]int{67, 9}, [2]int{257, 9})
	buf := bytes.NewBuffer(append(packed, 77))
	if out, err := dsymLZW(buf, 8); err != nil || string(out) != "ABABABAC" || !bytes.Equal(buf.Bytes(), []byte{77}) {
		t.Fatalf("dictionary reference, next-code, reset or padding: %q, %v",
			out,
			err)
	}

	for _, length := range []int{255, 256, 767, 1791, 3839, 8500} {
		want := bytes.Repeat([]byte{0xa5}, length)
		got, err := dsymLZW(bytes.NewBuffer(dsymTestLiterals(want)), length)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("LZW width transition after %d literals: %v",
				length,
				err)
		}
	}

	for _, malformed := range [][]byte{packed[:len(packed)-1], dsymTestBits([2]int{258, 9}), dsymTestBits([2]int{257, 9}), dsymTestLiterals(make([]byte, 9))} {
		if _, err := dsymLZW(bytes.NewBuffer(malformed), 8); err == nil {
			t.Error("accepted malformed LZW block")
		}
	}
}

func TestDSymSigma(t *testing.T) {
	packed := dsymTestBits([2]int{128, 8}, [2]int{2, 8}, [2]int{3, 8}, [2]int{0, 7}, [2]int{0, 8}, [2]int{258, 9}, [2]int{5, 9}, [2]int{1, 9}, [2]int{128, 8}, [2]int{3, 8})
	raw := append([]byte{2}, packed...)
	buf := bytes.NewBuffer(append(raw, 42))
	want := []byte{128, 129, 128, 1, 255, 255, 63, 62}
	if out, err := dsymSigma(buf, len(want)); err != nil || !bytes.Equal(out, want) || !bytes.Equal(buf.Bytes(), []byte{42}) {
		t.Fatalf("sigma-delta width adaptation, wrapping or padding: %v, %v",
			out,
			err)
	}

	for _, malformed := range [][]byte{raw[:len(raw)-1], {1, 0, 0, 0, 0}, {1}} {
		if _, err := dsymSigma(bytes.NewBuffer(malformed), 8); err == nil {
			t.Error("accepted malformed sigma-delta block")
		}
	}
}

func dsymTestSample(packing byte) []byte {
	var raw []byte
	for _, negative := range []bool{false, false, true, true, true, true, false, false, false, false, true, true, true, true, false, false} {
		value := byte(32)
		if negative {
			value = 224
		}

		switch packing {
		case 0:
			value = 0xc1
			if negative {
				value = 0xc0
			}
		case 3:
			level := int16(8316)
			if negative {
				level = -level
			}

			raw = binary.LittleEndian.AppendUint16(raw, uint16(level))
			continue
		case 4:
			value ^= 128
		case 5:
			value = 0xe0
			if negative {
				value = 0x1f
			}
		}

		raw = append(raw, value)
	}

	switch packing {
	case 1:
		for position := len(raw) - 1; position > 0; position-- {
			raw[position] -= raw[position-1]
		}

		raw = dsymTestLiterals(raw)
	case 4, 5:
		packed := []byte{255, raw[0]}
		for position := 1; position < len(raw); position++ {
			delta := int(int8(raw[position] - raw[position-1]))
			if delta <= 0 {
				packed = append(packed, byte(1-2*delta))
			} else {
				packed = append(packed, byte(2*delta))
			}
		}

		raw = packed
	}

	return append([]byte{packing}, raw...)
}

func dsymFixture(packing byte, packed, split bool) []byte {
	trackCount := 2
	if split {
		trackCount = 2001
	}

	raw := []byte{2, 1, 19, 19, 20, 18, 1, 11, 1, 8, 2, 0}
	raw = binary.LittleEndian.AppendUint16(raw, uint16(trackCount))
	raw = append(raw, 3, 0, 0, 4, 8, 0, 0)
	raw = append(raw, bytes.Repeat([]byte{128}, 61)...)
	raw = append(raw, 4, 8, 0, 0, 5)
	raw = append(raw, "Tune "...)
	raw = append(raw, bytes.Repeat([]byte{255}, 8)...)
	block := func(input []byte) {
		if packed {
			raw = append(raw, 1)
			raw = append(raw, dsymTestLiterals(input)...)
		} else {
			raw = append(raw, 0)
			raw = append(raw, input...)
		}
	}

	sequence := bytes.Repeat([]byte{255}, 32)
	for lane, track := range map[int]int{0: 0, 7: trackCount - 1, 8: trackCount - 1, 15: 0} {
		binary.LittleEndian.PutUint16(sequence[lane*2:], uint16(track))
	}

	block(sequence)
	tracks := make([]byte, trackCount*256)
	copy(tracks, []byte{0x4d, 0xc0, 0x13, 0, 0, 0x80, 0x0c, 0})
	copy(tracks[len(tracks)-256:], []byte{0xd9, 15, 0xd3, 2, 0, 0, 0, 0, 0, 0x40, 0x40, 0x20})
	if split {
		block(tracks[:2000*256])
		tracks = tracks[2000*256:]
	}

	block(tracks)
	for _, name := range []string{"bass", "lead"} {
		raw = append(raw, name...)
		raw = append(raw, 1, 0, 0, 4, 0, 0, 60, 5)
		raw = append(raw, dsymTestSample(packing)...)
	}

	block([]byte("end"))
	return raw
}

func dsymLoad(t *testing.T, raw []byte) *layout.Song {
	t.Helper()
	loaded, err := DSym(bytes.NewBuffer(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	return loaded.(*layout.Song)
}

func TestDSymPackedTracks(t *testing.T) {
	data := dsymLoad(t, dsymFixture(1, true, false))
	if data.Name != "Tune" || data.NumChannels != 8 || !slices.Equal(data.OrderList, []index.Pattern{0, 1}) || len(data.Instruments) != 63 {
		t.Fatal("incorrect Digital Symphony title, channels, sequence or bank")
	}

	first, second := data.Patterns[0][0].(layout.Row), data.Patterns[1][0].(layout.Row)
	if first[0].Note != 0x40 || first[0].Instrument != 1 || first[0].Info != 1 || first[0].Command != 'A'-'@' || first[7].Note != 0x50 || first[7].Instrument != 63 || first[7].Volume != 45 || first[4].HasNote() || second[0].Note != first[7].Note || second[7].Instrument != 1 {
		t.Fatal("lost track assignments, simultaneous notes, speed or volume")
	}

	if data.ChannelSettings[0].InitialPanning != panning.FromMOD(192) || data.ChannelSettings[6].InitialPanning != panning.FromMOD(64) {
		t.Fatal("incorrect DSym stereo orientation")
	}

	paired := data.Patterns[0][2].(*dsymRow).PlaybackChannel(7).(ultCell)
	if paired.Command != 'F'-'@' || paired.Info != 4 || paired.other != 'D' || paired.param != 0x20 {
		t.Fatal("lost 12-bit paired slide")
	}

	split := dsymFixture(2, false, true)
	split[8] = 0
	if !slices.Equal(dsmRender(t, data, 4), dsmRender(t, dsymLoad(t, split), 4)) {
		t.Fatal("packed tracks differ from raw version 0 tracks across a 2000-track boundary")
	}

	masked := dsymFixture(2, false, false)
	masked[92+1] &^= 1 << 4
	cell := dsymLoad(t, masked).Patterns[0][0].(layout.Row)[7]
	if cell.HasVolume() || cell.Note != 0x50 {
		t.Fatal("command mask should suppress the volume but not the note")
	}
}

func TestDSymSustainRelease(t *testing.T) {
	raw := dsymFixture(2, false, false)
	const (
		allowed  = 92
		sequence = allowed + 8 + 1
	)

	raw[sequence+14], raw[sequence+15] = 255, 255
	released := dsmRender(t, dsymLoad(t, raw), 4)
	raw[allowed+0x32/8] &^= 1 << (0x32 % 8)
	held := dsmRender(t, dsymLoad(t, raw), 4)
	tick := len(held) / 4
	if !slices.Equal(released[:tick], held[:tick]) {
		t.Fatal("release altered the attack before row 1")
	}

	var tail, after, sustain float64
	for number := range tick {
		tail += float64(released[tick+number][0] * released[tick+number][0])
		after += float64(released[3*tick+number][0] * released[3*tick+number][0])
		sustain += float64(held[3*tick+number][0] * held[3*tick+number][0])
	}

	if tail == 0 || sustain == 0 || after > sustain/100 {
		t.Fatalf("unset-repeat failed to play the tail then stop: tail %g, after %g, held %g",
			tail,
			after,
			sustain)
	}
}

func TestDSymSampleEncodings(t *testing.T) {
	for packing := range byte(6) {
		data := dsymLoad(t, dsymFixture(packing, true, false))
		inst := data.Instruments[62]
		pcm := inst.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
		if inst.Static.Name != "lead" || inst.SampleRate != 8651 || inst.Static.Volume != 60 || pcm.Sample.Length() != 16 {
			t.Fatalf("incorrect encoding %d second sample header or frame count", packing)
		}

		if pos, wrapped := pcm.SustainLoop.CalcPos(9, 16); wrapped || pos != 9 {
			t.Fatalf("encoding %d looped before the last frame", packing)
		}

		if pos, wrapped := pcm.SustainLoop.CalcPos(10, 16); !wrapped || pos != 2 {
			t.Fatalf("encoding %d did not loop from 10 to 2", packing)
		}

		control := byte(2)
		if packing == 0 || packing == 3 || packing == 5 {
			control = 3
		}

		want := dsmRender(t, dsymLoad(t, dsymFixture(control, false, false)), 4)
		if !slices.Equal(dsmRender(t, data, 4), want) {
			t.Errorf("encoding %d did not match signed PCM playback", packing)
		}
	}
}

func TestDSymRejectsMalformed(t *testing.T) {
	raw := dsymFixture(4, true, false)
	for _, end := range []int{16, 18, 85, 99, 104, bytes.Index(raw, []byte("bass")) + 14, len(raw) - 1} {
		if _, err := DSym(bytes.NewReader(raw[:end]), nil); err == nil {
			t.Errorf("accepted Digital Symphony truncated at %d", end)
		}
	}

	for _, offset := range []int{0, 7, 8, 9, 11, 13, 100, bytes.Index(raw, []byte("bass")) + 12} {
		bad := bytes.Clone(raw)
		bad[offset] = 255
		if _, err := DSym(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("accepted malformed Digital Symphony field at %d", offset)
		}
	}
}
