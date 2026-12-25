package load

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"
	"testing"

	itFeature "github.com/gotracker/playback/format/it/feature"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/plugin"
)

func dbmChunk(id string, data []byte) []byte {
	header := binary.BigEndian.AppendUint32([]byte(id), uint32(len(data)))
	return append(header, data...)
}

func dbmSong(name string, orders ...uint16) []byte {
	data := make([]byte, 44)
	copy(data, name)
	data = binary.BigEndian.AppendUint16(data, uint16(len(orders)))
	for _, order := range orders {
		data = binary.BigEndian.AppendUint16(data, order)
	}

	return data
}

func dbmPattern(rows uint16, events ...byte) []byte {
	header := binary.BigEndian.AppendUint16(nil, rows)
	header = binary.BigEndian.AppendUint32(header, uint32(len(events)))
	return append(header, events...)
}

func dbmModule(extra ...[]byte) []byte {
	info := []byte{0, 2, 0, 2, 0, 2, 0, 2, 0, 2}
	songs := append(dbmSong("One", 0, 1), dbmSong("Two", 1, 0)...)
	patterns := append(dbmPattern(3, 1, 0x3f, 0x40, 1, 12, 48, 15, 2, 0, 0, 0), dbmPattern(3, 2, 3, 0x40, 2, 0, 2, 1, 0x1f, 0, 0)...)
	bank := append(dbmWave(1, 32, bytes.Repeat([]byte{0xc0}, 32)...), dbmWave(4, 32, bytes.Repeat([]byte{0x40, 0, 1, 2}, 32)...)...)
	inst := append(dbmInstrument("Impulse", 2, 64, 8363, 0, 0), dbmInstrument("Low", 1, 64, 8363, 0, 0)...)
	chunks := [][]byte{[]byte("DBM0\x03\x01\x00\x00"), dbmChunk("SONG", songs), dbmChunk("PATT", patterns), dbmChunk("SMPL", bank), dbmChunk("INFO", info), dbmChunk("INST", inst)}
	return bytes.Join(append(chunks, extra...), nil)
}

func TestDBMSequences(t *testing.T) {
	input := dbmModule()
	for number, title := range []string{"One", "Two"} {
		features := []feature.Feature{itFeature.Sequence{Index: number}}
		data, err := DBM(bytes.NewReader(input), features)
		if err != nil {
			t.Fatal(err)
		}

		loaded := data.(*layout.Song[period.Hertz])
		cell := loaded.Patterns[0][0].(layout.Row[period.Hertz])[0]
		off := loaded.Patterns[1][1].(layout.Row[period.Hertz])[1]
		if loaded.Name != title || !slices.Equal(loaded.OrderList, []index.Pattern{index.Pattern(number), index.Pattern(1 - number)}) || cell.Note != 60 || !cell.HasVolume() || cell.VolPan != 48 || cell.Effect != 'A'-'@' || cell.EffectParameter != 2 || off.Note != 255 || !off.HasNote() {
			t.Fatal("incorrect song order, dual effects or key off")
		}

		audio := renderMDLDBM(t, data, 1)
		if len(audio) != 960 || number == 0 && audio[80][0] <= 0 || number == 1 && audio[80][0] >= 0 {
			t.Fatalf("incorrect sample in sequence %d", number)
		}
	}

	for _, number := range []int{-1, 2} {
		if _, err := DBM(bytes.NewReader(input), []feature.Feature{itFeature.Sequence{Index: number}}); err == nil {
			t.Fatal("invalid sequence accepted")
		}
	}
}

func TestDBMModuleEcho(t *testing.T) {
	dsp := []byte{0, 2, 0, 1, 0, 5, 0, 0, 0, 255, 0, 0}
	input := dbmModule(dbmChunk("DSPE", dsp))
	data, err := DBM(bytes.NewReader(input), nil)
	if err != nil {
		t.Fatal(err)
	}

	loaded := data.(*layout.Song[period.Hertz])
	plugins, routes := loaded.GetFilterPlugins()
	info := plugins[0]
	if len(plugins) != 1 || !slices.Equal(routes, []uint32{1, 0}) || info.Params != nil || info.Name == "echo" || plugin.BuiltinName(info.Saved) != "DigiBooster Pro Echo" || !bytes.Equal(info.Saved.Data, []byte("Echo\x05\x00\xff\x00")) {
		t.Fatal("incorrect DSP state or IT Echo selected")
	}

	wet := renderMDLDBM(t, data, 1)
	dsp[2] = 1
	dryData, err := DBM(bytes.NewReader(dbmModule(dbmChunk("DSPE", dsp))), nil)
	if err != nil {
		t.Fatal(err)
	}

	dry := renderMDLDBM(t, dryData, 1)
	want := (dry[80][0]*255 + dry[560][0]) / 256
	if len(dryData.(*layout.Song[period.Hertz]).FilterPlugins) != 0 || dry[80][0] <= 0 || math.Abs(float64(wet[80][0]-dry[80][0]/256)) > 0.0001 || math.Abs(float64(wet[560][0]-want)) > 0.0001 {
		t.Fatalf("expected 480-frame DBM delay: dry %v/%v wet %v/%v",
			dry[80],
			dry[560],
			wet[80],
			wet[560])
	}
}

func TestDBMEchoDefaults(t *testing.T) {
	data, err := DBM(bytes.NewReader(dbmModule(dbmChunk("DSPE", []byte{0, 2, 1, 0}))), nil)
	if err != nil {
		t.Fatal(err)
	}

	loaded := data.(*layout.Song[period.Hertz])
	if !slices.Equal(loaded.ChannelPlugins, []uint32{0, 1}) || !bytes.Equal(loaded.FilterPlugins[0].Saved.Data, []byte{'E', 'c', 'h', 'o', 80, 150, 80, 255}) {
		t.Fatal("incorrect default DBM delay, feedback, mix or crossfeed")
	}

	macros := loaded.ChannelSettings[0].Memory.Shared.Macros
	for index, expected := range []string{"F0F0807B", "F0F0817B", "F0F0827B", "F0F0837B"} {
		effect := convertDBMEffect(byte(32+index), 255)
		if effect.command != 'Z' || string(macros.Fixed[effect.param-128][:8]) != expected {
			t.Fatalf("incorrect echo macro %d", index)
		}
	}

	dry, err := DBM(bytes.NewReader(dbmModule()), nil)
	if err != nil {
		t.Fatal(err)
	}

	table := dry.(*layout.Song[period.Hertz]).ChannelSettings[0].Memory.Shared.Macros
	if table == nil || table.Fixed[0][0] != 0 {
		t.Fatal("dry DBM must not apply IT filter macros")
	}
}

func TestDBMInvalidModule(t *testing.T) {
	for _, invalid := range []struct {
		id     string
		offset int
		value  byte
	}{
		{"INFO", 8, 1}, {"INFO", 9, 0}, {"SONG", 44, 2}, {"SONG", 96, 1},
		{"INST", 31, 3}, {"SMPL", 4, 0xff}, {"PATT", 2, 0xff}, {"PATT", 6, 3},
	} {
		input := dbmModule()
		input[bytes.Index(input, []byte(invalid.id))+8+invalid.offset] = invalid.value
		if _, err := DBM(bytes.NewReader(input), nil); err == nil {
			t.Fatalf("accepted invalid %s at %d",
				invalid.id,
				invalid.offset)
		}
	}

	for _, extra := range [][]byte{dbmChunk("DSPE", []byte{0, 2, 1}), dbmChunk("DSPE", []byte{0, 1, 0, 5}), dbmChunk("PENV", []byte{0, 1}), dbmChunk("VENV", dbmCurve(3, 32, 16))} {
		if _, err := DBM(bytes.NewReader(dbmModule(extra)), nil); err == nil {
			t.Fatalf("accepted invalid %s", extra[:4])
		}
	}
}
