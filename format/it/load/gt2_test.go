package load

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"
	"testing"
	"testing/iotest"

	"github.com/gotracker/playback/format/it/layout"
	itPanning "github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
)

func gt2TestHeader(version byte) []byte {
	size := 228
	if version <= 5 {
		size = 238
	}

	data := make([]byte, size)
	copy(data, "GT2")
	data[3] = version
	binary.BigEndian.PutUint32(data[4:], uint32(size))
	copy(data[8:], "Assignments  ")
	binary.BigEndian.PutUint16(data[202:], 1999)
	if version <= 5 {
		copy(data[228:], []byte{0, 1, 0, 125, 15, 255, 0, 1, 8, 0})
	}

	return data
}

func gt2TestChunk(kind string, data []byte) []byte {
	chunk := make([]byte, 8)
	copy(chunk, kind)
	binary.BigEndian.PutUint32(chunk[4:], uint32(len(data)+8))
	return append(chunk, data...)
}

func gt2TestPattern(number, coding, key, volume byte) []byte {
	pattern := make([]byte, 24)
	pattern[1], pattern[19], pattern[21], pattern[23] = number, coding, 1, 1
	return gt2TestChunk("PATD", append(pattern, key, 3, 0, 0, volume))
}

func gt2TestSamples() ([]byte, []byte) {
	first := make([]byte, 56)
	first[1], first[35] = 4, 16
	copy(first[2:], "Positive")
	binary.BigEndian.PutUint16(first[36:], 6000)
	first[41], first[49], first[51] = 32, 32, 252
	first = append(first, bytes.Repeat([]byte{0x40, 0}, 16)...)
	second := make([]byte, 82)
	second[1], second[33], second[35], second[37] = 2, 16, 1, 2
	copy(second[2:], "Negative")
	second[40], second[45] = 1, 2
	binary.BigEndian.PutUint32(second[54:], 8000)
	second[61], second[69], second[77] = 16, 16, 90
	second = append(second, bytes.Repeat([]byte{0, 0xc0, 0, 0xe0}, 16)...)
	return gt2TestChunk("SAMP", first), gt2TestChunk("SAM2", second)
}

func gt2TestInstrument() []byte {
	inst := make([]byte, 308)
	inst[1], inst[33], inst[34] = 3, 192, 8
	copy(inst[2:], "Split keys")
	inst[52+48*2], inst[53+48*2] = 4, 12
	inst[52+72*2], inst[53+72*2] = 2, 244
	return gt2TestChunk("INST", inst)
}

func gt2Fixture(version byte, reverse bool) []byte {
	first, second := gt2TestSamples()
	chunks := [][]byte{
		gt2TestPattern(1, 1, 72, 0x30), gt2TestInstrument(),
		gt2TestChunk("JUNK", []byte{7}), first,
		gt2TestChunk("SONG", []byte{0, 2, 0, 1, 0, 5, 0, 1}),
		gt2TestPattern(5, 0, 48, 192), second,
		gt2TestChunk("PATS", []byte{0, 1}),
	}
	if version > 5 {
		chunks = append(chunks, gt2TestChunk("TCN2", []byte{0, 1, 0, 125, 0, 0, 0, 1, 0, 4, 0, 4, 0, 0}))
	}

	if reverse {
		slices.Reverse(chunks)
	}

	return bytes.Join([][]byte{gt2TestHeader(version), bytes.Join(chunks, nil), gt2TestChunk("ENDC", nil)}, nil)
}

func TestGT2ChunkOrderPlayback(t *testing.T) {
	for _, version := range []byte{0, 5, 6, 9} {
		data, err := GT2(bytes.NewReader(gt2Fixture(version, false)), nil)
		if err != nil {
			t.Fatalf("GT2 %d: %v",
				version,
				err)
		}

		loaded := data.(*layout.Song[period.Hertz])
		if loaded.Name != "Assignments" || !slices.Equal(loaded.OrderList, []index.Pattern{5, 1}) || loaded.RestartOrder != 1 || loaded.InitialTempo != 1 || loaded.InitialBPM != 125 {
			t.Fatalf("GT2 %d: incorrect order list or timing", version)
		}

		for position, key := range []note.Semitone{48, 72} {
			cell := loaded.Patterns[loaded.OrderList[position]][0].(layout.Row[period.Hertz])[0]
			if cell.GetNote() != note.Normal(key) || cell.Instrument != 3 || cell.VolPan != []byte{48, 32}[position] {
				t.Fatalf("GT2: incorrect PATD assignment: %v", cell)
			}

			mapped, pitch := loaded.GetInstrument(3, key)
			inst, ok := mapped.(*instrument.Instrument[period.Hertz, itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
			if !ok || pitch != 60 || inst.Static.Name != []string{"Positive", "Negative"}[position] || inst.Static.Volume != 48 || int(inst.SampleRate) != []int{12000, 16000}[position] {
				t.Fatalf("GT2: incorrect sample for key %d: %+v",
					key,
					mapped)
			}

			pcm := inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
			begin, end, looping := pcm.PlaybackBounds()
			frame, err := pcm.Sample.Read()
			if err != nil || !looping || begin != 0 || end != 16 || frame.Channels != position+1 || position == 0 && frame.Get(0) != 0.5 || position == 1 && (frame.Get(0) != -0.5 || frame.Get(1) != -0.25) {
				t.Fatalf("GT2: incorrect sample bounds or PCM for key %d", key)
			}

			pcm.Sample.Seek(0)
		}

		if mapped, _ := loaded.GetInstrument(3, 50); mapped != nil {
			t.Fatal("GT2 mapped an unassigned key")
		}

		audio := graoumfRender(t, loaded, 2)
		if len(audio) != 1920 || audio[480][0] <= 0 || audio[1440][0] >= 0 {
			t.Fatalf("GT2 %d: samples played in the wrong order or silently", version)
		}

		reordered, err := GT2(bytes.NewReader(gt2Fixture(version, true)), nil)
		if err != nil {
			t.Fatal(err)
		}

		if !slices.Equal(audio, graoumfRender(t, reordered, 2)) {
			t.Fatalf("GT2 %d: chunk order changed playback", version)
		}
	}
}

func TestGT2InstrumentEnvelopes(t *testing.T) {
	first, _ := gt2TestSamples()
	inst := append(gt2TestInstrument()[8:], make([]byte, 102+282*3)...)
	inst[37], inst[39], inst[41], inst[51], inst[409] = 1, 1, 1, 2, 3
	amp, pitch, pan := inst[410:], inst[410+282:], inst[410+564:]
	amp[1], amp[13], amp[21], amp[23] = 3, 0x21, 1, 1
	amp[10], amp[27], amp[28], amp[32] = 0x10, 4, 16, 8
	pitch[1], pitch[13], pitch[17], pitch[27] = 2, 0x10, 1, 2
	binary.BigEndian.PutUint16(pitch[32:], 1616)
	pan[1], pan[27], pan[33] = 2, 3, 127
	data := bytes.Join([][]byte{
		gt2TestHeader(9), gt2TestChunk("PATS", []byte{0, 1}),
		gt2TestChunk("SONG", []byte{0, 1, 0, 0, 0, 0}),
		gt2TestPattern(0, 1, 48, 0), gt2TestChunk("INST", inst), first,
	}, nil)
	loaded, err := GT2(bytes.NewReader(data), nil)
	if err != nil {
		t.Fatal(err)
	}

	mapped, _ := loaded.(*layout.Song[period.Hertz]).GetInstrument(3, 48)
	voice := mapped.(*instrument.Instrument[period.Hertz, itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
	pcm := voice.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
	if env := pcm.VolEnv; !env.Enabled || !env.Sustain.Enabled() || len(env.Values) != 3 || env.Values[1].Pos != 4 || env.Values[1].Y != 32 || env.Values[2].Pos != 5 || pcm.FadeOut.Amount != 0.125 {
		t.Fatalf("unexpected volume envelope: %+v", env)
	}

	if env := pcm.PitchFiltEnv; !env.Enabled || !env.Loop.Enabled() || env.Values[1].Y != 32 {
		t.Fatalf("unexpected pitch envelope: %+v", env)
	}

	if env := pcm.PanEnv; !env.Enabled || env.Values[0].Y != 128 || env.Values[1].Y != 256 {
		t.Fatalf("unexpected pan envelope: %+v", env)
	}
}

func TestGT2PatternTracks(t *testing.T) {
	for _, version := range []byte{5, 6} {
		first, _ := gt2TestSamples()
		pattern := make([]byte, 24)
		pattern[21], pattern[23] = 2, 3
		for _, cell := range [][5]byte{
			{48, 3}, {}, {42, 1},
			{48, 0, 0x90, 6}, {36}, {42, 1},
		} {
			pattern = append(pattern, cell[:]...)
		}

		data := bytes.Join([][]byte{
			gt2TestHeader(version), gt2TestChunk("PATD", pattern),
			gt2TestChunk("SONG", []byte{0, 2, 0, 0, 0, 0, 0, 1}),
			gt2TestChunk("PATS", []byte{0, 2}), gt2TestPattern(1, 1, 48, 0x50),
			gt2TestInstrument(), first, gt2TestChunk("TVOL", []byte{0, 2, 16, 0, 8, 0}),
		}, nil)
		loaded, err := GT2(bytes.NewReader(data), nil)
		if err != nil {
			t.Fatal(err)
		}

		module := loaded.(*layout.Song[period.Hertz])
		row := module.Patterns[0][1].(*graoumfOffsetRow)
		if row.Len() != 2 || module.ChannelSettings[1].ChannelVolume != 64 || row.Row[1].GetNote() != note.Normal(36) {
			t.Fatal("incorrect PATS or TVOL channel count")
		}

		narrow := module.Patterns[1][0].(layout.Row[period.Hertz])
		if len(narrow) != 2 || narrow[1].HasNote() || narrow[0].VolPan != 64 {
			t.Fatal("missing tracks were not left empty")
		}

		audio := graoumfRender(t, loaded, module.InitialTempo+1)
		var peak float64
		for _, frame := range audio[len(audio)-480:] {
			peak = max(peak, math.Abs(float64(frame[0])), math.Abs(float64(frame[1])))
		}

		const pcmStep = 1.0 / 32768
		if audio[480][0] <= 0 || version == 5 && (row.Row[0].EffectParameter != 0 || peak < pcmStep) || version == 6 && (row.Row[0].EffectParameter != 6 || peak >= pcmStep) {
			t.Fatalf("GT2 %d: offset %d, first %g, final peak %g",
				version,
				row.Row[0].EffectParameter,
				float64(audio[480][0]),
				peak)
		}
	}
}

func TestGT2DetectionAndBounds(t *testing.T) {
	fixture := gt2Fixture(9, false)
	reader := bytes.NewReader(append(bytes.Clone(fixture), 1, 2, 3))
	if _, err := GT2(iotest.OneByteReader(reader), nil); err != nil || reader.Len() != 3 {
		t.Fatalf("GT2 ENDC boundary: %v, %d bytes left",
			err,
			reader.Len())
	}

	if _, err := GT2(bytes.NewReader(gtkFixture(4)), nil); err == nil {
		t.Fatal("GT2 accepted GTK data")
	}

	for _, size := range []int{0, 227, 228 + 7, 228 + 8 + 23, len(fixture) - 9, len(fixture) - 1} {
		if _, err := GT2(bytes.NewReader(fixture[:size]), nil); err == nil {
			t.Errorf("GT2 accepted %d-byte prefix", size)
		}
	}

	for _, test := range []struct {
		name, chunk string
		offset      int
		bytes       []byte
	}{
		{"signature", "", 2, []byte{'K'}},
		{"version", "", 3, []byte{10}},
		{"year", "", 202, []byte{0, 0}},
		{"header size", "", 4, []byte{255, 255, 255, 255}},
		{"missing PATS", "PATS", 0, []byte{'?'}},
		{"missing SONG", "SONG", 0, []byte{'?'}},
		{"short chunk", "JUNK", 7, []byte{7}},
		{"large chunk", "JUNK", 4, []byte{255, 255, 255, 255}},
		{"channels", "PATS", 9, []byte{65}},
		{"order count", "SONG", 9, []byte{3}},
		{"missing pattern", "SONG", 13, []byte{2}},
		{"duplicate pattern", "PATD", 9, []byte{5}},
		{"coding", "PATD", 27, []byte{2}},
		{"rows", "PATD", 28, []byte{255, 255}},
		{"track stride", "PATD", 30, []byte{255, 255}},
		{"instrument slot", "INST", 9, []byte{0}},
		{"short extension", "INST", 59, []byte{2}},
		{"encoded SAMP", "SAMP", 63, []byte{1}},
		{"short SAMP", "SAMP", 49, []byte{34}},
		{"external SAM2", "SAM2", 39, []byte{1}},
		{"data offset", "SAM2", 82, []byte{0, 0, 0, 7}},
		{"sample length", "SAM2", 66, []byte{255, 255, 255, 255}},
	} {
		data := bytes.Clone(fixture)
		start := bytes.Index(data, []byte(test.chunk))
		if start < 0 {
			t.Fatalf("fixture missing %q", test.chunk)
		}

		copy(data[start+test.offset:], test.bytes)
		if _, err := GT2(bytes.NewReader(data), nil); err == nil {
			t.Errorf("GT2 accepted invalid %s", test.name)
		}
	}
}
