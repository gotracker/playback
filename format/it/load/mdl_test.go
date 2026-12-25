package load

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice/loop"
)

func mdlChunk(id string, data []byte) []byte {
	header := binary.LittleEndian.AppendUint32([]byte(id), uint32(len(data)))
	return append(header, data...)
}

func mdlInfo(orders ...byte) []byte {
	info := make([]byte, 91)
	copy(info, "Track test ")
	info[52], info[56], info[57], info[58] = byte(len(orders)), 255, 2, 125
	for lane := range mdlMaxChannels {
		info[59+lane] = 0xff
	}

	info[59] = 64
	return mdlChunk("IN", append(info, orders...))
}

func mdlTrack(data ...byte) []byte {
	header := binary.LittleEndian.AppendUint16([]byte{1, 0}, uint16(len(data)))
	return mdlChunk("TR", append(header, data...))
}

func TestMDLLegacyTracks(t *testing.T) {
	patterns := make([]byte, 65)
	patterns[0], patterns[1], patterns[5] = 1, 1, 1
	sample := make([]byte, 58)
	sample[0], sample[1], sample[44], sample[56] = 1, 3, 4, 200
	binary.LittleEndian.PutUint16(sample[42:], 4200)
	input := bytes.Join([][]byte{[]byte("DMDL\x00"), mdlInfo(0), mdlChunk("PA", patterns), mdlTrack(15, 61, 3, 5, 0, 2, 7, 121), mdlChunk("IS", sample), mdlChunk("SA", []byte{1, 2, 3, 4})}, nil)
	data, err := MDL(bytes.NewReader(input), nil)
	if err != nil {
		t.Fatal(err)
	}

	loaded := data.(*layout.Song[period.Hertz])
	if loaded.Name != "Track test" || loaded.GetNumChannels() != 3 || !loaded.ChannelSettings[2].Muted || loaded.ChannelSettings[2].InitialPanning != 256 || len(loaded.Patterns[0]) != 64 {
		t.Fatal("incorrect legacy layout or muted track")
	}

	for row, key := range []int{60, 60, 60, -1, 60, 255} {
		cells := loaded.Patterns[0][row].(layout.Row[period.Hertz])
		if cells[1].HasNote() || cells[0] != cells[2] || cells[0].HasNote() != (key >= 0) || key >= 0 && int(cells[0].Note) != key {
			t.Fatalf("incorrect track reconstruction on row %d", row)
		}
	}

	if len(loaded.Instruments) != 1 || loaded.Instruments[0].SampleRate != 8400 || loaded.Instruments[0].Static.Volume != 50 {
		t.Fatal("incorrect legacy sample")
	}
}

func renderMDLDBM(t *testing.T, data song.Data, ticks int) []mixing.StereoFrame {
	t.Helper()
	var user settings.UserSettings
	user.Reset()
	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	out := sampler.NewSampler(48000, 2, 1, nil)
	out.Stereo = &mixing.StereoMixer{}
	var audio []mixing.StereoFrame
	for range ticks {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		audio = append(audio, out.Stereo.Frames...)
	}

	return audio
}

func mdlModernModule() []byte {
	pattern := make([]byte, 21)
	pattern[0], pattern[1], pattern[2], pattern[19] = 1, 1, 3, 1
	info := mdlInfo(0, 0)
	info[6+54] = 1
	header := make([]byte, 59)
	header[0], header[45], header[53], header[58] = 2, 4, 4, 4
	binary.LittleEndian.PutUint32(header[41:], 4182)
	samples := append([]byte{2}, header...)
	header[0], header[45], header[53], header[58] = 4, 8, 8, 11
	samples = append(samples, header...)
	packed := binary.LittleEndian.AppendUint32(nil, 4)
	packed = binary.LittleEndian.AppendUint32(packed, 30|2<<5|2<<10|2<<15)
	packed = binary.LittleEndian.AppendUint32(packed, 8)
	packed = binary.LittleEndian.AppendUint64(packed, 0x1f00|0x0200<<13|0x0200<<26|0x0200<<39)
	inst := make([]byte, 35)
	inst[0], inst[1], inst[2] = 1, 3, 2
	copy(inst[3:], "Split")
	for _, slot := range []byte{2, 4} {
		inst = append(inst, slot, slot*30-1, 192, 0xc3, 64, 0xc4, 64, 0, 0, 0, 0, 0, 0, 0x85)
	}

	curve := func(id string, number, first, last byte) []byte {
		block := make([]byte, 34)
		copy(block, []byte{1, number, 7, first, 4, last})
		block[32], block[33] = 0x31, 0x10
		return mdlChunk(id, block)
	}

	return bytes.Join([][]byte{[]byte("DMDL\x11"), mdlChunk("SA", packed), info, mdlChunk("PA", pattern), mdlTrack(0xff, 49, 3, 192, 0x14, 0, 8, 15, 61, 3, 7, 121), mdlChunk("II", inst), mdlChunk("IS", samples), curve("VE", 3, 64, 32), curve("PE", 4, 32, 48), curve("FE", 5, 32, 33)}, nil)
}

func TestMDLInstrumentPlayback(t *testing.T) {
	data, err := MDL(bytes.NewReader(mdlModernModule()), nil)
	if err != nil {
		t.Fatal(err)
	}

	loaded := data.(*layout.Song[period.Hertz])
	first, _ := loaded.GetInstrument(3, 59)
	second, _ := loaded.GetInstrument(3, 60)
	if loaded.RestartOrder != 1 || first == nil || second == nil || first == second || len(loaded.Instruments) != 2 {
		t.Fatal("invalid keyboard or restart")
	}

	for slot, inst := range loaded.Instruments {
		voice := inst.Inst.(*amsPCM)
		_, pingPong := voice.Loop.(*loop.PingPong)
		begin, end, enabled := voice.PlaybackBounds()
		if inst.Static.Name != "Split" || inst.Static.Volume != 48 || inst.SampleRate != 8364 || !enabled || begin != 0 || end != 4 || pingPong != (slot == 1) {
			t.Fatal("invalid sample settings")
		}

		if !voice.VolEnv.Enabled || !voice.VolEnv.Sustain.Enabled() || !voice.VolEnv.Loop.Enabled() || len(voice.VolEnv.Values) != 2 || voice.VolEnv.Values[1].Pos != 4 || voice.VolEnv.Values[1].Y != 32 || !voice.PanEnv.Enabled || voice.PanEnv.Values[1].Y != 192 || !voice.PitchFiltEnv.Enabled || voice.PitchFiltEnv.Values[1].Y != 1 {
			t.Fatal("invalid volume, pan or frequency envelope")
		}
	}

	audio := renderMDLDBM(t, data, 4)
	if len(audio) != 3840 || audio[1700][0] <= 0 || audio[3600][1] >= 0 {
		t.Fatal("packed 8-bit and 16-bit zones did not both play")
	}
}

func TestMDLKeepVolume(t *testing.T) {
	input := mdlModernModule()
	track := bytes.Index(input, []byte("TR")) + 10
	input[track+3], input[track+4] = 64, 0
	secondZone := bytes.Index(input, []byte("II")) + 6 + 35 + 14
	play := func(level, flags byte) []mixing.StereoFrame {
		input[secondZone+2], input[secondZone+3] = level, flags
		data, err := MDL(bytes.NewReader(input), nil)
		if err != nil {
			t.Fatal(err)
		}

		return renderMDLDBM(t, data, 4)
	}

	kept := play(192, 0x83)
	if !slices.Equal(kept, play(64, 0xc3)) || slices.Equal(kept, play(192, 0xc3)) {
		t.Fatal("disabled sample volume must preserve the previous channel level")
	}
}

func TestMDLExtendedOffset(t *testing.T) {
	patterns := make([]byte, 65)
	patterns[0], patterns[1] = 1, 1
	sample := make([]byte, 58)
	sample[0], sample[1], sample[56] = 1, 1, 255
	binary.LittleEndian.PutUint16(sample[42:], 24000)
	play := func(high, level byte) []mixing.StereoFrame {
		offset := int(high)<<16 | 0x2300
		wave := append(make([]byte, offset), bytes.Repeat([]byte{64}, 256)...)
		binary.LittleEndian.PutUint32(sample[44:], uint32(len(wave)))
		track := mdlTrack(0xff, 61, 1, level, 14, 0xf0|high, 0x23, 0xef, 61, 1, 14, 0xf0, 0)
		input := bytes.Join([][]byte{[]byte("DMDL\x00"), mdlInfo(0), mdlChunk("PA", patterns), track, mdlChunk("IS", sample), mdlChunk("SA", wave)}, nil)
		data, err := MDL(bytes.NewReader(input), nil)
		if err != nil {
			t.Fatal(err)
		}

		return renderMDLDBM(t, data, 3)
	}

	audio := play(1, 0)
	if audio[100][0] <= 0 || audio[2*960+100][0] <= 0 {
		t.Fatal("EF1 -23 and EF0 -00 did not both play the sample at 0x12300")
	}

	quiet := play(1, 64)
	if !slices.Equal(quiet, play(0, 64)) || quiet[100][0] <= 0 || quiet[100][0] >= audio[100][0] {
		t.Fatal("explicit volume with EF1 -23 did not match the quieter EF0 -23 control")
	}
}

func TestMDLMissingPatternNumbers(t *testing.T) {
	for _, number := range []byte{254, 255} {
		input := mdlModernModule()
		orders := bytes.Index(input, []byte("IN")) + 6 + 91
		input[orders] = number
		if _, err := MDL(bytes.NewReader(input), nil); err == nil {
			t.Errorf("accepted missing MDL pattern %d as a playback marker", number)
		}
	}
}

func TestMDLInvalidModule(t *testing.T) {
	for _, invalid := range []struct {
		id     string
		offset int
		value  byte
	}{
		{"IN", 53, 2}, {"IN", 91, 4}, {"PA", 1, 33}, {"PA", 19, 2},
		{"TR", 3, 4}, {"TR", 4, 1}, {"TR", 4, 2}, {"TR", 2, 2},
		{"IS", 49, 0xff}, {"IS", 60, 2}, {"SA", 3, 0xff}, {"II", 35, 7}, {"VE", 1, 64},
	} {
		input := mdlModernModule()
		input[bytes.Index(input, []byte(invalid.id))+6+invalid.offset] = invalid.value
		if _, err := MDL(bytes.NewReader(input), nil); err == nil {
			t.Fatalf("accepted invalid %s at %d",
				invalid.id,
				invalid.offset)
		}
	}
}
