package load

import (
	"bytes"
	"encoding/binary"
	"math"
	"reflect"
	"testing"

	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/song"
)

func mt2TestHeader() []byte {
	data := make([]byte, 384)
	copy(data, "MT20")
	data[8], data[9] = 0x50, 2
	copy(data[42:], "MadTracker")
	data[106], data[110], data[112] = 1, 1, 2
	binary.LittleEndian.PutUint16(data[114:], 882)
	data[116], data[117] = 3, 4
	return data
}

func mt2TestPattern(rows int, events []byte) []byte {
	data := binary.LittleEndian.AppendUint16(nil, uint16(rows))
	data = binary.LittleEndian.AppendUint32(data, uint32(len(events)))
	data = append(data, events...)
	if len(events)&1 != 0 {
		data = append(data, 0)
	}

	return data
}

func TestMT2Pattern(t *testing.T) {
	var header mt2Header
	channels, err := header.read(bytes.NewReader(mt2TestHeader()))
	if err != nil || channels != 2 {
		t.Fatal("incorrect MT2 header", err)
	}

	plain := make([]byte, 3*2*7)
	copy(plain, []byte{49, 1, 0x70})
	copy(plain[14:], plain[:7])
	plain[28] = 97
	copy(plain[35:], []byte{0, 0, 0, 0, 0x10, 140, 20})
	packed := []byte{0xff, 1, 7, 49, 1, 0x70, 1, 97, 0xff, 1, 0, 0x70, 0x10, 140, 20}
	var first song.Pattern
	for mode, events := range [][]byte{plain, packed} {
		header.Flags = uint32(mode)
		src := amsReader{data: mt2TestPattern(3, events)}
		budget := imfMT2MaxCells
		pattern, legacy, err := header.pattern(&src, channels, &budget)
		if err != nil || !legacy || len(src.data) != 0 {
			t.Fatal("invalid MT2 pattern or timing mode", err)
		}

		row := pattern[2].(layout.Row[period.Hertz])
		if row[0].Note != 255 || row[1].Effect.ToRune() != 'T' || row[1].EffectParameter != 140 || first != nil && !reflect.DeepEqual(pattern, first) {
			t.Fatalf("packed/unpacked mismatch: %v", pattern)
		}

		first = pattern
	}

	precise := binary.LittleEndian.AppendUint64(nil, math.Float64bits(1102.5))
	if bpm, timing := header.timing(true, precise); bpm != 125 || timing.Mode != song.TempoClassic {
		t.Fatal("embedded IT tempo must select classic timing and ignore BPM+")
	}

	if bpm, timing := header.timing(false, precise); bpm != 200 || timing.Mode != song.TempoModern || timing.RowsPerBeat != 4 {
		t.Fatal("native timing must use BPM+, ticks and lines per beat")
	}
}

func TestMT2DrumOrders(t *testing.T) {
	data := mt2TestHeader()
	data[106], data[108], data[122] = 4, 1, 2
	data[118] = mt2Packed | mt2Automation | mt2DrumAuto | mt2MasterAuto
	binary.LittleEndian.PutUint16(data[382:], 266)
	var header mt2Header
	channels, err := header.read(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}

	drums := make([]byte, 274)
	drums[0], drums[19], drums[20], drums[21] = 2, 1, 0xff, 1
	extra := mdlChunk("VST2", []byte{1, 0, 0, 0})
	input := binary.LittleEndian.AppendUint32(nil, uint32(len(extra)))
	input = append(input, extra...)
	input = append(input, mt2TestPattern(2, []byte{3, 49, 1, 0xff, 2, 0})...)
	for lane := range 2 {
		part := make([]byte, 34)
		part[0], part[2+4*lane], part[3+4*lane] = 1, 0x81, 255
		input = append(input, part...)
	}

	automation := make([]byte, 12*8+260)
	automation[0] = 1
	src := amsReader{data: append(input, automation...)}
	loaded, err := header.arrangement(&src, channels, drums, nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(src.data) != 0 || loaded.RestartOrder != 1 || loaded.GetNumChannels() != 10 || !reflect.DeepEqual(loaded.OrderList, []index.Pattern{0, 1, 2, 1}) {
		t.Fatal("incorrect drum orders or automation alignment")
	}

	for number, pattern := range loaded.Patterns {
		cells := pattern[0].(layout.Row[period.Hertz])
		if cells[0].Note != 60 || !cells[0].HasNote() {
			t.Fatal("lost melodic lane")
		}

		for lane, cell := range cells[2:] {
			hit := number < 2 && lane == number
			if cell.HasNote() != hit || hit && (cell.Instrument != byte(lane+3) || cell.VolPan != 64 || cell.EffectParameter != 0xd1) {
				t.Fatal("drum lane leaked across orders or lost its delay")
			}
		}
	}
}

func mt2TestRecord(name string, data []byte, adjust int) []byte {
	record := make([]byte, 32)
	copy(record, name)
	record = binary.LittleEndian.AppendUint32(record, uint32(len(data)-adjust))
	return append(record, data...)
}

func mt2TestSample(length, depth, channels, flags byte) []byte {
	fields := make([]byte, 26)
	fields[0], fields[8], fields[9], fields[10], fields[11] = length, depth, channels, flags, 1
	binary.LittleEndian.PutUint32(fields[4:], 12000)
	fields[16], fields[21], fields[23] = length/(depth*channels), 128, 49
	return mt2TestRecord("Wave", fields, 0)
}

func TestMT2StereoSamples(t *testing.T) {
	input := bytes.Join([][]byte{
		mt2TestSample(4, 1, 2, 0), mt2TestSample(4, 1, 1, 1), mt2TestSample(8, 2, 2, 0), make([]byte, 253*36),
		{10, 3, 2, 1}, {3, 0, 0, 0}, make([]byte, 12), []byte("ext"), {255, 1, 1, 0, 2, 0, 0xff, 0xff},
	}, nil)
	src := amsReader{data: input}
	bank, err := readMT2Samples(&src, 3)
	if err != nil {
		t.Fatal(err)
	}

	for slot, want := range [][]byte{{10, 12, 13, 16}, nil, {255, 1, 1, 2, 0, 2, 1, 2}} {
		sample := &bank[slot]
		if err := sample.readPCM(&src); err != nil {
			t.Fatal(err)
		}

		if want == nil {
			if sample.Header.Length != 0 {
				t.Fatal("external sample is not silent")
			}

			continue
		}

		data, _, err := decodeSample(&sample.FullSample, 2)
		if err != nil || !bytes.Equal(data, want) || sample.Header.Length != 2 || sample.Header.LoopEnd != 2 {
			t.Fatalf("stereo delta sample %d: %v, %v",
				slot,
				data,
				err)
		}
	}
}

func mt2TestModule(packed, legacy, envelope bool) []byte {
	const rows = 7
	data := mt2TestHeader()
	data[122], data[124] = 3, 2
	binary.LittleEndian.PutUint16(data[382:], 266)
	drums := make([]byte, 274)
	drums[0], drums[4] = 1, 1
	for lane := 2; lane < 8; lane++ {
		drums[2+lane*2] = 0xff
	}

	data = append(data, drums...)
	extra := mdlChunk("BPM+", binary.LittleEndian.AppendUint64(nil, math.Float64bits(1102.5)))
	data = binary.LittleEndian.AppendUint32(data, uint32(len(extra)))
	data = append(data, extra...)
	events := make([]byte, rows*2*7)
	if packed {
		data[118] = 1
		events = []byte{7, 49, 1, 0x90, 1, 97, 3, 50, 1, 1, 97, 0xff, 2, 0}
		if legacy {
			events = append(events, 0x70, 0x10, 125, 20, 0xff, 5, 0)
		} else {
			events = append(events, 0xff, 6, 0)
		}
	} else {
		copy(events, []byte{49, 1, 0x90})
		events[14], events[28], events[29], events[42] = 97, 50, 1, 97
		if legacy {
			copy(events[11:], []byte{0x10, 125, 20})
		}
	}

	data = append(data, mt2TestPattern(rows, events)...)
	part := make([]byte, 2+rows*32)
	part[0], part[2+4*32], part[3+4*32] = rows, 0x81, 128
	data = append(data, part...)
	inst := make([]byte, 112)
	inst[0], inst[2+49] = 2, 1
	if envelope {
		inst[108] = 1
		env := make([]byte, 72)
		copy(env, []byte{3, 3, 1})
		copy(env[8:], []byte{0, 0, 64, 0, 1, 0, 64, 0, 2, 0, 0, 0})
		inst = append(inst, env...)
	}

	plugin := make([]byte, 144)
	plugin[0], plugin[106] = 1, 4
	return bytes.Join([][]byte{
		data, mt2TestRecord("Split", inst, 4), mt2TestRecord("Default", nil, 0), mt2TestRecord("Plugin", plugin, 4), make([]byte, 252*36),
		mt2TestSample(4, 1, 1, 8), mt2TestSample(8, 2, 1, 2), make([]byte, 254*36),
		{0, 128, 0, 0, 0, 0, 0, 0}, {1, 128, 0, 0, 0, 0, 0, 0}, {0, 128, 0, 0, 0, 0, 0, 0},
		{64, 0, 0, 0}, {0, 192, 0, 0, 0, 0, 0, 0},
	}, nil)
}

func TestMT2Playback(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		frames := 1200
		if legacy {
			frames = 960
		}

		var control []mixing.StereoFrame
		for _, packed := range []bool{false, true} {
			data, err := MT2(bytes.NewReader(mt2TestModule(packed, legacy, false)), nil)
			if err != nil {
				t.Fatal(err)
			}

			loaded := data.(*layout.Song[period.Hertz])
			if loaded.InitialTempo != 3 || loaded.Name != "MadTracker" || loaded.GetNumChannels() != 10 || (loaded.Timing.Mode == song.TempoClassic) != legacy {
				t.Fatal("incorrect MT2 playback layout")
			}

			audio := renderMDLDBM(t, loaded, 16)
			if len(audio) != frames*16 || control != nil && !reflect.DeepEqual(control, audio) {
				t.Fatalf("packed=%t legacy=%t: %d frames or PCM mismatch",
					packed,
					legacy,
					len(audio))
			}

			control = audio
			for tick, sign := range map[int]int{1: 1, 5: 0, 7: -1, 11: 0, 12: 0, 13: 1, 14: 1} {
				value := audio[frames*tick+frames/2][0]
				if sign == 0 && value != 0 || sign < 0 && value >= 0 || sign > 0 && value <= 0 {
					t.Fatalf("legacy=%t tick %d: got %v, want sign %d",
						legacy,
						tick,
						value,
						sign)
				}
			}
		}
	}
}

func TestMT2Assignments(t *testing.T) {
	data, err := MT2(bytes.NewReader(mt2TestModule(true, false, true)), nil)
	if err != nil {
		t.Fatal(err)
	}

	loaded := data.(*layout.Song[period.Hertz])
	first, key := loaded.GetInstrument(1, 60)
	second, syncKey := loaded.GetInstrument(1, 61)
	fallback, _ := loaded.GetInstrument(2, 61)
	plugin, _ := loaded.GetInstrument(3, 60)
	if first == nil || second == nil || first == second || key != 60 || syncKey != 60 || fallback == nil || plugin != nil || !loaded.IsUnmappedKey(1, 11) || !loaded.IsUnmappedKey(1, 108) {
		t.Fatal("incorrect mapped, synchronized, fallback or plugin-only assignment")
	}

	if len(loaded.Instruments) != 5 || loaded.Resampler != nil {
		t.Fatal("unexpected zone count or global resampling change")
	}

	for slot, zone := range loaded.Instruments {
		nearest := zone.Static.Resampler != nil && zone.Static.Resampler.Mode() == sampling.Nearest
		if nearest != (slot == 0 || slot == 1 || slot == 3) {
			t.Fatalf("wrong resampling override for zone %d", slot)
		}
	}

	voice := loaded.Instruments[0].Inst.(*amsPCM)
	if !voice.VolEnv.Enabled || !voice.VolEnv.Sustain.Enabled() || voice.VolEnv.Values[2].Y != 0 {
		t.Fatal("invalid MT2 volume sustain")
	}

	audio := renderMDLDBM(t, loaded, 6)
	if audio[3000][0] <= 0 || audio[6900][0] != 0 {
		t.Fatal("key-off did not release the sustained volume envelope")
	}
}

func TestMT2HeaderClock(t *testing.T) {
	input := mt2TestModule(true, false, false)
	copy(input[bytes.Index(input, []byte("BPM+")):], "SKIP")
	binary.LittleEndian.PutUint16(input[114:], 1000)
	data, err := MT2(bytes.NewReader(input), nil)
	if err != nil {
		t.Fatal(err)
	}

	loaded := data.(*layout.Song[period.Hertz])
	if loaded.InitialBPM != 220 || loaded.Timing.Fraction != song.TempoPrecision/2 {
		t.Fatal("lost fractional MT2 tempo")
	}

	const expected = 10 * 1000 * 48000 / 44100
	if frames := len(renderMDLDBM(t, data, 10)); frames < expected || frames > expected+1 {
		t.Fatalf("expected 1000 frames per tick at 44100 Hz, got %d frames in ten ticks at 48000 Hz", frames)
	}
}

func TestMT2EarlyInstruments(t *testing.T) {
	for _, version := range []uint16{0x200, 0x201} {
		header := mt2TestHeader()
		binary.LittleEndian.PutUint16(header[8:], version)
		header[122], header[124] = 1, 1
		inst := make([]byte, 106+int(version-0x200)*2)
		inst[0] = 1
		inst = append(inst, make([]byte, 2*72)...)
		input := bytes.Join([][]byte{
			header, make([]byte, 4), mt2TestPattern(2, append([]byte{49, 1}, make([]byte, 26)...)),
			mt2TestRecord("Early", inst, 0), make([]byte, 254*36), mt2TestSample(4, 1, 1, 0), make([]byte, 255*36),
			{0, 128, 0, 0, 0, 0, 0, 0}, {64, 0, 0, 0},
		}, nil)
		data, err := MT2(bytes.NewReader(input), nil)
		if err != nil {
			t.Fatal(err)
		}

		if data.GetNumChannels() != 2 || renderMDLDBM(t, data, 1)[500][0] <= 0 {
			t.Fatalf("MT2 %x: implicit envelopes or sample table misaligned", version)
		}
	}
}

func TestMT2Malformed(t *testing.T) {
	input := mt2TestModule(true, false, true)
	for _, length := range []int{3, 383, 640, 667, 686, len(input) - 40, len(input) - 1} {
		if _, err := MT2(bytes.NewReader(input[:length]), nil); err == nil {
			t.Fatalf("accepted %d bytes", length)
		}
	}

	for _, offset := range []int{0, 9, 107, 112, 125, 126, 385, 661, 683, bytes.Index(input, []byte("Split")) + 35, bytes.Index(input, []byte("Wave")) + 39} {
		previous := input[offset]
		input[offset] = 255
		if _, err := MT2(bytes.NewReader(input), nil); err == nil {
			t.Fatalf("accepted invalid MT2 byte at %d", offset)
		}

		input[offset] = previous
	}

	header := mt2Header{Flags: mt2Packed, Channels: 1}
	budget := imfMT2MaxCells
	src := amsReader{data: mt2TestPattern(1, []byte{0xff, 1, 7})}
	if _, _, err := header.pattern(&src, 1, &budget); err == nil {
		t.Fatal("packed event consumed padding as data")
	}
}
