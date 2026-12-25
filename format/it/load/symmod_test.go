package load

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/period"
)

func symMODTestValue(kind int32, value uint32) []byte {
	id := binary.BigEndian.AppendUint32(nil, uint32(kind))
	return binary.BigEndian.AppendUint32(id, value)
}

func symMODTestChunk(kind int32, data []byte, pack bool) []byte {
	if pack {
		stream := symMODTestPack(len(data))
		for len(data) != 0 {
			count := min(len(data), 255)
			stream = append(stream, 0, byte(count))
			stream = append(stream, data[:count]...)
			data = data[count:]
		}

		data = append(stream, 255)
	}

	return append(symMODTestValue(kind, uint32(len(data))), data...)
}

func symMODTestSong(packed bool) []byte {
	instruments := symMODTestInstruments(true)
	instruments[142] = 1
	positions := make([]byte, 64)
	positions[5], positions[11], positions[13], positions[15], positions[17] = 2, 1, 2, 1, 2
	positions[45], positions[47], positions[49] = 1, 3, 7
	orders := make([]byte, 80)
	orders[3], orders[8], orders[9] = 1, 255, 254
	orders[17], orders[19], orders[23] = 99, 1, 1
	orders[33], orders[35], orders[41] = 1, 1, 5
	orders[54], orders[55], orders[67] = 255, 255, 1
	events := []byte{
		0, 36, 100, 0, 0, 36, 100, 2,
		0, 255, 0, 0, 0, 255, 0, 0,
		0, 36, 100, 2, 0, 255, 0, 0,
		0, 255, 0, 0, 0, 255, 0, 0,
	}

	first := bytes.Repeat([]byte{64}, 512)
	second := bytes.Repeat([]byte{192}, 512)
	kind := int32(-11)
	if packed {
		kind = -17
		first = symMODTestPack(512, 0, 1, 64, 3, 255, 3, 255, 3, 1, 255)
		second = symMODTestPack(512, 0, 1, 192, 3, 255, 3, 255, 3, 1, 255)
	}

	return bytes.Join([][]byte{
		[]byte("SymM\x00\x00\x00\x01"), symMODTestValue(-1, 2), symMODTestValue(-2, 2),
		symMODTestValue(-5, 4), symMODTestValue(10, 2500), symMODTestChunk(-14, instruments, packed),
		symMODTestChunk(kind, first, false), symMODTestChunk(kind, second, false), {255, 255, 255, 244},
		symMODTestChunk(-13, events, packed), symMODTestChunk(-10, positions, packed), symMODTestChunk(-15, orders, packed),
	}, nil)
}

func TestSymMODPositionPlayback(t *testing.T) {
	var control []mixing.StereoFrame
	for _, packed := range []bool{false, true} {
		data, err := SymMOD(bytes.NewReader(symMODTestSong(packed)), nil)
		if err != nil {
			t.Fatal(err)
		}

		loaded := data.(*layout.Song[period.Hertz])
		if !slices.Equal(loaded.OrderList, []index.Pattern{0, 0, index.NextPattern, 1}) || len(loaded.Patterns) != 2 || len(loaded.Patterns[0]) != 2 || loaded.InitialTempo != 1 {
			t.Fatal("position order, repeat, skip, end or speed mismatch")
		}

		crossing := loaded.Patterns[0][1].(layout.Row[period.Hertz])
		last := loaded.Patterns[1][0].(layout.Row[period.Hertz])
		if crossing[0].Note != 60 || crossing[0].Instrument != 3 || last[0].Note != 60 || last[1].Note != 72 || last[0].Effect != 1 || last[0].EffectParameter != 3 {
			t.Fatal("pattern crossing, position plus sequence transpose or NoTranspose mismatch")
		}

		audio := renderMDLDBM(t, data, 5)
		if len(audio) != 4800 || audio[500][0] != 0 || audio[1160][0] <= 0 || audio[1760][0] >= 0 || audio[3080][0] <= 0 || audio[3680][0] >= 0 || audio[4040][1] <= 0 {
			t.Fatalf("incorrect delayed virtual playback: %v %v %v %v %v %v",
				audio[500],
				audio[1160],
				audio[1760],
				audio[3080],
				audio[3680],
				audio[4040])
		}

		if packed && !slices.Equal(control, audio) {
			t.Fatal("PACK song and delta bank differ from uncompressed audio")
		}

		control = audio
	}
}

func TestSymMODPlaybackFrom(t *testing.T) {
	input := symMODTestSong(false)
	events := bytes.Index(input, symMODTestValue(-13, 32)) + 8
	copy(input[events+8:], []byte{7, 255, 64, 0, 0, 255, 0, 0, 6, 36, 64, 2})
	input = append(input, symMODTestValue(-6, 100)...)
	data, err := SymMOD(bytes.NewReader(input), nil)
	if err != nil {
		t.Fatal(err)
	}

	loaded := data.(*layout.Song[period.Hertz])
	if loaded.InitialBPM != 124 || loaded.Patterns[0][1].(*sampleStartRow).starts[0] != 512 {
		t.Fatal("tempo scaling or additive sample offset lost")
	}

	audio := renderMDLDBM(t, data, 2)
	if audio[200][0] != 0 || audio[1150][0] >= 0 {
		t.Fatal("replay started before the selected sample position")
	}
}

func TestSymMODLongStereoPosition(t *testing.T) {
	instruments := symMODTestInstruments(false)[:512]
	instruments[132], instruments[388] = 1, 2
	maestro := make([]byte, 24)
	copy(maestro, "MAESTRO")
	maestro = append(maestro, bytes.Repeat([]byte{64, 0, 192, 0}, 1024)...)
	position, sequence := make([]byte, 32), make([]byte, 16)
	position[5], position[12], position[13], position[15], sequence[3] = 2, 1, 1, 2, 1
	events := bytes.Repeat([]byte{0, 255, 0, 0}, 257*2)
	copy(events, []byte{0, 36, 50, 0})
	copy(events[256*8:], []byte{0, 37, 100, 0, 0, 39, 100, 1})
	input := bytes.Join([][]byte{
		[]byte("SymM\x00\x00\x00\x01"), symMODTestValue(-1, 2), symMODTestValue(-2, 257),
		symMODTestChunk(-14, instruments, true), symMODTestChunk(-11, maestro, false),
		symMODTestChunk(-13, events, true), symMODTestChunk(-10, position, false), symMODTestChunk(-15, sequence, false),
	}, nil)
	data, err := SymMOD(bytes.NewReader(input), nil)
	if err != nil {
		t.Fatal(err)
	}

	loaded := data.(*layout.Song[period.Hertz])
	if !slices.Equal(loaded.OrderList, []index.Pattern{0, 1, 0, 1}) || len(loaded.Patterns[0]) != 256 || len(loaded.Patterns[1]) != 1 {
		t.Fatal("position must repeat as a whole across pattern boundaries")
	}

	last := loaded.Patterns[1][0].(layout.Row[period.Hertz])
	if last[1].Note != 63 || last[1].Instrument != 2 {
		t.Fatal("stereo duplication overwrote an explicit event")
	}

	audio := renderMDLDBM(t, data, 1)
	if audio[400][0] <= 0 || audio[400][1] >= 0 {
		t.Fatal("expected both halves of the interleaved MAESTRO sample")
	}
}

func TestSymMODInvalid(t *testing.T) {
	input := symMODTestSong(false)
	positions := bytes.Index(input, symMODTestValue(-10, 64)) + 8
	sequences := bytes.Index(input, symMODTestValue(-15, 80)) + 8
	for _, offset := range []int{0, 7, 11, 12, 20, 31, 44, positions + 4, positions + 9, positions + 10, positions + 12, sequences + 1, sequences + 3} {
		invalid := bytes.Clone(input)
		invalid[offset] = 254
		if _, err := SymMOD(bytes.NewReader(invalid), nil); err == nil {
			t.Fatalf("accepted damaged field at %d", offset)
		}
	}

	packed := symMODTestSong(true)
	for length := range len(packed) {
		if _, err := SymMOD(bytes.NewReader(packed[:length]), nil); err == nil {
			t.Fatalf("accepted truncated song at %d", length)
		}
	}

	for _, suffix := range [][]byte{symMODTestValue(-7, 1), symMODTestValue(-10, 0xffffffff), symMODTestChunk(-13, make([]byte, 32), false)} {
		if _, err := SymMOD(bytes.NewReader(append(input, suffix...)), nil); err == nil {
			t.Fatalf("accepted invalid chunk %x", suffix)
		}
	}
}
