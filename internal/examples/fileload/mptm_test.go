package main

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"slices"
	"strings"
	"testing"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/format"
	"github.com/gotracker/playback/format/it"
	itFeature "github.com/gotracker/playback/format/it/feature"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/plugin"
	"github.com/gotracker/playback/song"
)

type mptField struct {
	id   string
	data []byte
}

func mptBlock(id string, fields ...mptField) []byte {
	block := append([]byte{'2', '2', '8', byte(len(id))}, id...)
	block = append(block, 0x1f, 8, 0, 1, 0x4a, 0, 0xcc, 4, 1)
	block = binary.LittleEndian.AppendUint16(block, uint16(len(fields))<<2|1)
	mapPointer := len(block)
	block = binary.LittleEndian.AppendUint64(block, 0)
	var directory []byte
	for _, field := range fields {
		directory = append(directory, byte(len(field.id)<<1))
		directory = append(directory, field.id...)
		directory = binary.LittleEndian.AppendUint16(directory, uint16(len(block))<<2|1)
		directory = binary.LittleEndian.AppendUint16(directory, uint16(len(field.data))<<2|1)
		block = append(block, field.data...)
	}

	binary.LittleEndian.PutUint64(block[mapPointer:], uint64(len(block))<<2|3)
	return append(block, directory...)
}

func mptSequences() []byte {
	first := mptBlock("mptSeq", mptField{"l", []byte{1, 0}}, mptField{"a", []byte{0, 0}})
	second := mptBlock("mptSeq",
		mptField{"l", []byte{3, 0}}, mptField{"a", []byte{0xfe, 0xff, 0, 0, 0xff, 0xff}},
		mptField{"s", []byte{3, 0, 0, 0}}, mptField{"r", []byte{1, 0}},
		mptField{"t", binary.LittleEndian.AppendUint32(nil, 100*song.TempoPrecision)})
	return mptBlock("mptSeqC", mptField{"n", []byte{2}}, mptField{"c", []byte{1}},
		mptField{"\x00", first}, mptField{"\x01", second})
}

func mptModule(base, tail []byte) []byte {
	module := slices.Clone(base)
	binary.LittleEndian.PutUint16(module[40:], 0x891)
	binary.LittleEndian.PutUint16(module[42:], 0x888)
	return binary.LittleEndian.AppendUint32(append(module, tail...), uint32(len(base)))
}

func TestMPTMOpenMPTWriter(t *testing.T) {
	module, err := os.ReadFile("testdata/openmpt-sequences.mptm")
	if err != nil {
		t.Fatal(err)
	}

	for _, first := range []bool{false, true} {
		data, loader, err := format.LoadFromReader("", bytes.NewReader(module))
		pattern, frames, pitch := index.Pattern(1), 200, period.Hertz(9000)
		if first {
			data, loader, err = format.LoadFromReader("mptm", bytes.NewReader(module), itFeature.Sequence{Index: 0})
			pattern, frames, pitch = 0, 160, 8000
		}

		if err != nil || loader != it.MPTM {
			t.Fatal("OpenMPT writer", first, err)
		}

		if !slices.Equal(data.GetOrderList(), []index.Pattern{pattern}) || data.GetInitialTempo() != 2 {
			t.Fatal("sequence", first, data.GetOrderList(), data.GetInitialTempo())
		}

		host := seekRecorder{slot: 2}
		player, err := machine.NewMachine(data, settings.UserSettings{SlotHost: &host})
		if err != nil {
			t.Fatal(err)
		}

		channels := player.(interface {
			GetChannelPeriod(index.Channel) (period.Hertz, error)
		})
		output := pullOutput(8000)
		for tick := range 5 {
			if err := player.Tick(output); err != nil {
				t.Fatal(first, tick, err)
			}

			if got, err := channels.GetChannelPeriod(0); err != nil || got != pitch || len(output.Stereo.Frames) != frames || fmEnergy(output.Stereo.Frames) == 0 {
				t.Fatal("render", first, tick, got, len(output.Stereo.Frames), fmEnergy(output.Stereo.Frames), err)
			}
		}

		var writes []float32
		for _, processor := range host.instances {
			writes = append(writes, processor.values...)
		}

		if first && len(writes) != 0 || !first && !slices.Equal(writes, []float32{1, 0.5, 0}) {
			t.Error("OpenMPT parameter notes", first, writes)
		}
	}
}

func TestMPTMTruncatedPayload(t *testing.T) {
	module, err := os.ReadFile("testdata/openmpt-sequences.mptm")
	if err != nil {
		t.Fatal(err)
	}

	tail := int(binary.LittleEndian.Uint32(module[len(module)-4:]))
	for _, size := range []int{tail, tail + 1, tail + 3, tail + 7, tail + 8, tail + 40, len(module) - 4, len(module) - 1} {
		for _, hint := range []string{"", "it", "mptm"} {
			if _, _, err := format.LoadFromReader(hint, bytes.NewReader(module[:size])); err == nil || !strings.Contains(err.Error(), "MPTM") {
				t.Error("truncated extension", size, hint, err)
			}
		}
	}

	binary.LittleEndian.PutUint16(module[42:], 0x214)
	for size := 4; size <= 8; size++ {
		for _, hint := range []string{"", "it"} {
			if _, _, err := format.LoadFromReader(hint, bytes.NewReader(module[:tail+size])); err == nil || !strings.Contains(err.Error(), "MPTM") {
				t.Error("orphaned MPTM signature", size, hint, err)
			}
		}
	}

	module[tail+5] = 'x'
	if _, loader, err := format.LoadFromReader("", bytes.NewReader(module[:tail+7])); err != nil || loader != it.IT {
		t.Error("nonmatching identifier", err)
	}
}

func TestMPTMSequences(t *testing.T) {
	base := timingIT(t, 150)
	tail := mptBlock("mptm", mptField{"mptSeqC", mptSequences()})
	for _, magic := range []string{"IMPM", "tpm."} {
		copy(base, magic)
		module := mptModule(base, tail)
		for _, hint := range []string{"", ".MPTM"} {
			saved, loader, err := format.LoadFromReader(hint, bytes.NewReader(module))
			if err != nil || loader != it.MPTM {
				t.Fatal(magic, hint, err)
			}

			restart := saved.(interface{ GetRestartOrder() index.Order }).GetRestartOrder()
			if !slices.Equal(saved.GetOrderList(), []index.Pattern{index.NextPattern, 0, index.InvalidPattern}) || restart != 1 || saved.GetInitialTempo() != 3 || len(renderSequence(t, saved, 1)[0]) != 200 {
				t.Fatal("saved sequence", saved.GetOrderList())
			}

			first, _, err := format.LoadFromReader(hint, bytes.NewReader(module), itFeature.Sequence{Index: 0})
			if err != nil || !slices.Equal(first.GetOrderList(), []index.Pattern{0}) || len(renderSequence(t, first, 1)[0]) != 160 {
				t.Fatal("explicit first sequence", err)
			}
		}

		for _, selected := range []int{-1, 2} {
			if _, _, err := format.LoadFromReader("", bytes.NewReader(module), itFeature.Sequence{Index: selected}); err == nil {
				t.Error("accepted invalid sequence", selected)
			}
		}
	}

	for size := 0; size < len(tail); size++ {
		if _, _, err := format.LoadFromReader("mptm", bytes.NewReader(mptModule(base, tail[:size]))); err == nil {
			t.Fatal("accepted truncated map", size)
		}
	}
}

func TestMPTMPatternCount(t *testing.T) {
	for _, count := range []uint16{254, 255} {
		base := mptInstrumentSong(t, 61, 8000)
		extra := uint32(count-2) * 4
		base = slices.Insert(base, 209, make([]byte, extra)...)
		binary.LittleEndian.PutUint16(base[38:], count)
		for _, pointer := range []int{193, 197, 201, 205} {
			binary.LittleEndian.PutUint32(base[pointer:], binary.LittleEndian.Uint32(base[pointer:])+extra)
		}

		payload := binary.LittleEndian.Uint32(base[197:]) + 72
		binary.LittleEndian.PutUint32(base[payload:], binary.LittleEndian.Uint32(base[payload:])+extra)
		for pointer := uint32(209); pointer < 209+extra; pointer += 4 {
			copy(base[pointer:pointer+4], base[205:209])
		}

		module := mptModule(base, mptBlock("mptm", mptField{"2", []byte{1, 0, 253, 0}}))
		data, _, err := format.LoadFromReader("mptm", bytes.NewReader(module))
		if count == 254 {
			if err != nil || !slices.Equal(data.GetOrderList(), []index.Pattern{253}) {
				t.Error("highest supported pattern", err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "pattern count") {
			t.Error("accepted excess stored pattern", err)
		}
	}
}

func TestMPTMPatternRowLimit(t *testing.T) {
	for _, rows := range []uint16{256, 257} {
		base := mptInstrumentSong(t, 61, 8000)
		binary.LittleEndian.PutUint32(base[205:], uint32(len(base)))
		base = binary.LittleEndian.AppendUint16(base, rows)
		base = binary.LittleEndian.AppendUint16(base, rows)
		base = append(base, make([]byte, 4+int(rows))...)
		for _, pattern := range []byte{0, 1} {
			module := mptModule(base, mptBlock("mptm", mptField{"2", []byte{1, 0, pattern, 0}}))
			data, _, err := format.LoadFromReader("mptm", bytes.NewReader(module))
			if rows == 256 {
				if err != nil || !slices.Equal(data.GetOrderList(), []index.Pattern{index.Pattern(pattern)}) {
					t.Error("valid row limit", pattern, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "257 rows") {
				t.Error("missing row limit", pattern, err)
			}
		}
	}
}

func TestMPTMTruncatedProperties(t *testing.T) {
	base := mptInstrumentSong(t, 60, 8000)
	tail := mptBlock("mptm", mptSongFields()...)
	properties := []byte("STPM..TD\x02\x00\x90\x01")
	for size := 5; size <= len(properties); size++ {
		module := mptModule(append(base, properties[:size]...), tail)
		data, _, err := format.LoadFromReader("", bytes.NewReader(module))
		if size == len(properties) {
			if err != nil || data.GetInitialBPM() != 400 {
				t.Fatal("saved tempo", err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "MPTM") {
			t.Error("accepted incomplete song property", size, err)
		}
	}

	for _, properties := range []string{"XTPM.PiM\x02\x00\x01", "STPMTEST\x04\x00abc", "STP"} {
		module := mptModule(append(base, properties...), tail)
		if _, _, err := format.LoadFromReader("mptm", bytes.NewReader(module)); err == nil {
			t.Error("accepted incomplete properties", properties)
		}
	}
}

func TestMPTMTruncatedPattern(t *testing.T) {
	base := mptInstrumentSong(t, 61, 8000)
	pattern := binary.LittleEndian.Uint32(base[205:])
	packed := slices.Clone(base[pattern : pattern+16])
	binary.LittleEndian.PutUint32(base[205:], uint32(len(base)))
	for _, length := range []uint16{7, 8} {
		binary.LittleEndian.PutUint16(packed, length)
		module := mptModule(append(base, packed[:15]...), mptBlock("mptm", mptSongFields()...))
		if _, _, err := format.LoadFromReader("mptm", bytes.NewReader(module)); err == nil {
			t.Error("accepted truncated packed pattern", length)
		}
	}
}

func TestMPTMReferencedPatterns(t *testing.T) {
	base := mptInstrumentSong(t, 61, 8000)
	pattern := binary.LittleEndian.Uint32(base[205:])
	fields := mptSongFields()
	load := func() error {
		_, _, err := format.LoadFromReader("mptm", bytes.NewReader(mptModule(base, mptBlock("mptm", fields...))))
		return err
	}

	binary.LittleEndian.PutUint16(base[pattern+2:], 0)
	if err := load(); err == nil {
		t.Error("accepted zero-row pattern")
	}

	binary.LittleEndian.PutUint32(base[205:], 0)
	if err := load(); err != nil {
		t.Fatal("blank 64-row pattern", err)
	}

	sequence := func(pattern byte) []byte {
		return mptBlock("mptSeq", mptField{"l", []byte{1, 0}}, mptField{"a", []byte{pattern, 0}})
	}
	fields[0].data = mptBlock("mptSeqC", mptField{"n", []byte{2}}, mptField{"c", []byte{1}},
		mptField{"\x00", sequence(3)}, mptField{"\x01", sequence(1)})
	if err := load(); err == nil {
		t.Error("accepted absent pattern in stored sequence")
	}
}

func TestMPTMSharedRestart(t *testing.T) {
	base := append(mptInstrumentSong(t, 60, 8000), "STPM..PR\x02\x00\x01\x00"...)
	orders := []byte{0, 0, 1, 0}
	fields := []mptField{{"l", []byte{2, 0}}, {"a", orders}}
	first := mptBlock("mptSeq", append(fields, mptField{"r", []byte{0, 0}})...)
	second := mptBlock("mptSeq", fields...)
	set := mptBlock("mptSeqC", mptField{"n", []byte{2}}, mptField{"c", []byte{1}},
		mptField{"\x00", first}, mptField{"\x01", second})
	module := mptModule(base, mptBlock("mptm", mptField{"mptSeqC", set}))
	legacy := mptModule(base, mptBlock("mptm", mptField{"2", append([]byte{2, 0}, orders...)}))
	binary.LittleEndian.PutUint16(legacy[40:], 0x88e)
	for _, test := range []struct {
		module   []byte
		selected int
		want     index.Order
	}{{module, -1, 1}, {module, 0, 0}, {module, 1, 1}, {legacy, -1, 1}} {
		data, _, err := format.LoadFromReader("", bytes.NewReader(test.module))
		if test.selected >= 0 {
			data, _, err = format.LoadFromReader("mptm", bytes.NewReader(test.module), itFeature.Sequence{Index: test.selected})
		}

		if err != nil {
			t.Fatal(err)
		}

		if got := data.(interface{ GetRestartOrder() index.Order }).GetRestartOrder(); got != test.want {
			t.Error("restart order", test.selected, got, test.want)
		}
	}

	base[len(base)-1] = 1
	if _, _, err := format.LoadFromReader("mptm", bytes.NewReader(mptModule(base, mptBlock("mptm", mptField{"mptSeqC", set})))); err == nil {
		t.Error("accepted an unrepresentable shared restart")
	}
}

func TestMPTMDirectoryOrder(t *testing.T) {
	sequence := mptBlock("mptSeq", mptField{"l", []byte{1, 0}}, mptField{"a", []byte{1, 0}})
	directory := sequence[len(sequence)-12:]
	first := slices.Clone(directory[:6])
	copy(directory, directory[6:])
	copy(directory[6:], first)
	load := func() (song.Data, error) {
		set := mptBlock("mptSeqC", mptField{"n", []byte{1}}, mptField{"\x00", sequence})
		module := mptModule(mptInstrumentSong(t, 60, 8000), mptBlock("mptm", mptField{"mptSeqC", set}))
		data, _, err := format.LoadFromReader("mptm", bytes.NewReader(module))
		return data, err
	}

	if data, err := load(); err != nil || !slices.Equal(data.GetOrderList(), []index.Pattern{1}) {
		t.Error("out-of-order directory", err)
	}

	copy(directory[2:4], directory[8:10])
	if _, err := load(); err == nil {
		t.Error("accepted overlapping sequence fields")
	}
}

func TestMPTMSequenceTempo(t *testing.T) {
	const maximum = song.MaxExtendedBPM * song.TempoPrecision
	const baseBPM = 125
	base := mptInstrumentSong(t, 60, 8000)
	first := mptBlock("mptSeq", mptField{"l", []byte{1, 0}}, mptField{"a", []byte{0, 0}})
	for _, tempo := range []uint32{0, song.TempoPrecision - 1, song.TempoPrecision, maximum, maximum + 1} {
		second := mptBlock("mptSeq", mptField{"l", []byte{1, 0}}, mptField{"a", []byte{1, 0}},
			mptField{"t", binary.LittleEndian.AppendUint32(nil, tempo)})
		set := mptBlock("mptSeqC", mptField{"n", []byte{2}}, mptField{"c", []byte{0}},
			mptField{"\x00", first}, mptField{"\x01", second})
		module := mptModule(base, mptBlock("mptm", mptField{"mptSeqC", set}))
		saved, _, savedErr := format.LoadFromReader("", bytes.NewReader(module))
		selected, _, selectedErr := format.LoadFromReader("mptm", bytes.NewReader(module), itFeature.Sequence{Index: 1})
		if tempo == song.TempoPrecision-1 || tempo == maximum+1 {
			if savedErr == nil || selectedErr == nil {
				t.Error("invalid stored tempo", tempo, savedErr, selectedErr)
			}

			continue
		}

		want := baseBPM
		if tempo != 0 {
			want = int(tempo) / song.TempoPrecision
		}

		if savedErr != nil || selectedErr != nil || saved.GetInitialBPM() != baseBPM || selected.GetInitialBPM() != want {
			t.Error("valid sequence tempo", tempo, savedErr, selectedErr)
		}
	}
}

func TestMPTMSharedSpeed(t *testing.T) {
	const speedOffset = 50
	const override = 3
	first := mptBlock("mptSeq", mptField{"l", []byte{1, 0}}, mptField{"a", []byte{0, 0}},
		mptField{"s", binary.LittleEndian.AppendUint32(nil, override)})
	second := mptBlock("mptSeq", mptField{"l", []byte{1, 0}}, mptField{"a", []byte{1, 0}})
	set := mptBlock("mptSeqC", mptField{"n", []byte{2}}, mptField{"c", []byte{0}},
		mptField{"\x00", first}, mptField{"\x01", second})
	for _, speed := range []byte{0, 2} {
		base := mptInstrumentSong(t, 60, 8000)
		base[speedOffset] = speed
		module := mptModule(base, mptBlock("mptm", mptField{"mptSeqC", set}))
		saved, _, savedErr := format.LoadFromReader("", bytes.NewReader(module))
		selected, _, selectedErr := format.LoadFromReader("mptm", bytes.NewReader(module), itFeature.Sequence{Index: 1})
		if speed == 0 {
			if savedErr == nil || selectedErr == nil {
				t.Error("invalid inherited speed", savedErr, selectedErr)
			}

			continue
		}

		if savedErr != nil || selectedErr != nil || saved.GetInitialTempo() != override || selected.GetInitialTempo() != int(speed) {
			t.Error("sequence speeds", speed, savedErr, selectedErr)
		}
	}
}

func TestMPTMSequenceSpeed(t *testing.T) {
	for _, speed := range []uint32{0, 1, 255, 256, math.MaxUint32} {
		sequence := mptBlock("mptSeq", mptField{"l", []byte{1, 0}}, mptField{"a", []byte{0, 0}},
			mptField{"s", binary.LittleEndian.AppendUint32(nil, speed)})
		set := mptBlock("mptSeqC", mptField{"n", []byte{1}}, mptField{"\x00", sequence})
		module := mptModule(timingIT(t, 150), mptBlock("mptm", mptField{"mptSeqC", set}))
		data, _, err := format.LoadFromReader("", bytes.NewReader(module))
		if speed == 0 || speed > 255 {
			if err == nil {
				t.Error("accepted sequence speed", speed)
			}
		} else if err != nil || data.GetInitialTempo() != int(speed) {
			t.Error("sequence speed", speed, err)
		}
	}
}

func TestMPTMUnsupportedVersion(t *testing.T) {
	module := mptModule(timingIT(t, 150), mptBlock("mptm", mptField{"mptSeqC", mptSequences()}))
	for _, version := range []uint16{0x888, 0x892, 0x1000, 0x5130} {
		binary.LittleEndian.PutUint16(module[40:], version)
		for _, hint := range []string{"", "it", "mptm"} {
			if _, _, err := format.LoadFromReader(hint, bytes.NewReader(module)); err == nil || !strings.Contains(err.Error(), "MPTM") {
				t.Error("accepted unsupported MPTM version", version, hint, err)
			}
		}
	}
}

func mptInstrumentSong(t *testing.T, secondNote byte, rate uint32, command ...byte) []byte {
	t.Helper()
	var module bytes.Buffer
	write := func(parts ...any) {
		t.Helper()
		for _, part := range parts {
			if err := binary.Write(&module, binary.LittleEndian, part); err != nil {
				t.Fatal(err)
			}
		}
	}

	header := itfile.ModuleHeader{OrderCount: 1, InstrumentCount: 1, SampleCount: 1, PatternCount: 2, Flags: 13, InitialSpeed: 2, InitialTempo: 125, GlobalVolume: 128, MixingVolume: 128, PanningSeparation: 128}
	copy(header.IMPM[:], "IMPM")
	for channel := range header.ChannelPan {
		header.ChannelPan[channel] = 0xff
	}

	header.ChannelPan[0], header.ChannelPan[1] = 32, 32
	header.ChannelVol[0], header.ChannelVol[1] = 64, 64
	write(header, byte(0))
	pointers := module.Len()
	write([4]uint32{}, []byte("CHFX"), uint32(8), [2]uint32{1, 0})
	write([]byte("FX00"), uint32(156), []byte("OMXD"), uint32(0xef3e932c), [120]byte{}, uint32(24), [6]float32{0, 1, 0, 1, 1, 0})

	var instrument [554]byte
	copy(instrument[:], "IMPI")
	instrument[24], instrument[25], instrument[30] = 128, 32, 1
	for key := range 120 {
		instrument[64+2*key], instrument[65+2*key] = byte(key), 1
	}

	binary.LittleEndian.PutUint32(module.Bytes()[pointers:], uint32(module.Len()))
	write(instrument)
	var sample [80]byte
	copy(sample[:], "IMPS")
	sample[17], sample[18], sample[19], sample[46] = 64, 0x11, 64, 1
	sample[48], sample[56] = 64, 64
	binary.LittleEndian.PutUint32(sample[60:], rate)
	sampleOffset := module.Len()
	binary.LittleEndian.PutUint32(module.Bytes()[pointers+4:], uint32(sampleOffset))
	write(sample)
	for pattern, key := range []byte{60, secondNote} {
		binary.LittleEndian.PutUint32(module.Bytes()[pointers+8+4*pattern:], uint32(module.Len()))
		row := []byte{0x81, 3, key, 1}
		if pattern == 1 && len(command) != 0 {
			row[1] |= 8
			row = append(row, command...)
		}

		write(uint16(len(row)+4), uint16(4), uint32(0), row, [4]byte{})
	}

	binary.LittleEndian.PutUint32(module.Bytes()[sampleOffset+72:], uint32(module.Len()))
	for frame := range 64 {
		module.WriteByte(byte(frame*3 + 1))
	}

	return module.Bytes()
}

func mptSongFields() []mptField {
	sequence := func(pattern byte) []byte {
		return mptBlock("mptSeq", mptField{"l", []byte{1, 0}}, mptField{"a", []byte{pattern, 0}})
	}
	sequences := mptBlock("mptSeqC", mptField{"n", []byte{2}}, mptField{"c", []byte{1}},
		mptField{"\x00", sequence(0)}, mptField{"\x01", sequence(1)})
	return []mptField{{"mptSeqC", sequences}}
}

func mptOverlay(events []byte) mptField {
	pattern := mptBlock("mptP", mptField{"data", events})
	return mptField{"mptPc", mptBlock("mptPc", mptField{"\x01\x00", pattern}, mptField{"num", []byte{2, 0}})}
}

func TestMPTMPattern(t *testing.T) {
	base := mptInstrumentSong(t, 61, 8000)
	host := seekRecorder{slot: 2}
	load := func(fields ...mptField) machine.MachineTicker {
		t.Helper()
		module := mptModule(base, mptBlock("mptm", fields...))
		data, _, err := format.LoadFromReader("", bytes.NewReader(module))
		if err != nil {
			t.Fatal(err)
		}

		player, err := machine.NewMachine(data, settings.UserSettings{SlotHost: &host})
		if err != nil {
			t.Fatal(err)
		}

		return player
	}

	control := load(mptSongFields()...)
	events := []byte{0x82, 3, 0xfc, 1, 0, 0x81, 11, 0xfb, 2, 2, 0x82, 0x31, 0xfb, 3, 0xe7, 0, 2, 0, 0}
	player := load(append(mptSongFields(), mptOverlay(events))...)
	if !player.(machine.PluginControl).SetPluginParameter(2, 2, 1) {
		t.Fatal("missing second slot")
	}

	got, want := pullOutput(8000), pullOutput(8000)
	for tick, level := range []float32{0, 0, 0.5, 1, 1, 1, 1, 1} {
		if !control.(machine.PluginControl).SetPluginParameter(1, 0, level) {
			t.Fatal("missing Echo processor")
		}

		if err := control.Tick(want); err != nil {
			t.Fatal(err)
		}

		if err := player.Tick(got); err != nil {
			t.Fatal(err)
		}

		if !slices.Equal(got.Stereo.Frames, want.Stereo.Frames) || (fmEnergy(got.Stereo.Frames) > 0) != (tick < 3) {
			t.Fatal("overlay PCM", tick, level, fmEnergy(got.Stereo.Frames), fmEnergy(want.Stereo.Frames))
		}
	}

	if values := host.instances[1].values; !slices.Equal(values, []float32{1, 0.5, 0}) {
		t.Error("simultaneous hosted slide", values)
	}
}

func TestMPTMChannelLimit(t *testing.T) {
	for _, test := range []struct {
		declared     uint32
		width, event byte
	}{
		{64, 2, 64}, {65, 2, 1}, {64, 2, 65}, {0, 0, 65},
		{64, 4, 64}, {65536, 4, 1}, {65536 + 64, 4, 1}, {math.MaxUint32, 4, 1},
	} {
		base := mptInstrumentSong(t, 60, 8000)
		pattern := binary.LittleEndian.Uint32(base[205:])
		base[pattern+8] = 0x80 | test.event
		if test.width != 0 {
			base = append(base, "STPM...C"...)
			base = append(base, test.width, 0)
			base = append(base, binary.LittleEndian.AppendUint32(nil, test.declared)[:test.width]...)
		}

		module := mptModule(base, mptBlock("mptm", mptSongFields()...))
		data, _, err := format.LoadFromReader("mptm", bytes.NewReader(module))
		if test.event == 64 {
			if err != nil || data.GetNumChannels() != 64 {
				t.Error("channel 64", err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "channel") {
			t.Error("unsupported channel", test, err)
		}
	}
}

func TestMPTMOverlayChannel(t *testing.T) {
	base := mptInstrumentSong(t, 61, 8000)
	base[64+2], base[128+2] = 32, 64
	fields := append(mptSongFields(), mptOverlay([]byte{0x83, 3, 0xfc, 1, 0, 0, 0, 0}))
	data, _, err := format.LoadFromReader("mptm", bytes.NewReader(mptModule(base, mptBlock("mptm", fields...))))
	if err != nil {
		t.Fatal(err)
	}

	if data.GetNumChannels() != 3 {
		t.Fatal("overlay-only channel", data.GetNumChannels())
	}

	player, err := machine.NewMachine(data, settings.UserSettings{})
	if err != nil {
		t.Fatal(err)
	}

	output := pullOutput(8000)
	if err := player.Tick(output); err != nil || fmEnergy(output.Stereo.Frames) == 0 {
		t.Error("missing automation", err)
	}
}

func TestMPTMControlTiming(t *testing.T) {
	for _, test := range []struct {
		speed, delay, control byte
		ticks                 int
		want                  []float32
	}{
		{1, 0, 0xfb, 1, []float32{0}},
		{2, 0x62, 0xfb, 4, []float32{0.75, 0.5, 0.25, 0}},
		{2, 0xe1, 0xfb, 4, []float32{0.75, 0.5, 0.25, 0}},
		{2, 0xe1, 0xfc, 4, []float32{0}},
	} {
		base := mptInstrumentSong(t, 60, 8000, 'S'-'@', test.delay)
		base[50] = test.speed
		fields := append(mptSongFields(), mptOverlay([]byte{0x82, 11, test.control, 2, 2, 0, 0, 0, 0}))
		data, _, err := format.LoadFromReader("mptm", bytes.NewReader(mptModule(base, mptBlock("mptm", fields...))))
		if err != nil {
			t.Fatal(err)
		}

		host := seekRecorder{slot: 2}
		player, err := machine.NewMachine(data, settings.UserSettings{SlotHost: &host})
		if err != nil {
			t.Fatal(err)
		}

		if !player.(machine.PluginControl).SetPluginParameter(2, 2, 1) {
			t.Fatal("missing second slot")
		}

		for range test.ticks + 1 {
			if err := player.Tick(pullOutput(8000)); err != nil {
				t.Fatal(err)
			}
		}

		if values := host.instances[0].values[1:]; !slices.Equal(values, test.want) {
			t.Error(test, values)
		}
	}
}

type mptQuantizedSlot struct {
	seekRecorder
	reads       int
	unavailable bool
}

func (host *mptQuantizedSlot) OpenSlot(slot uint32, _ *filter.SavedPlugin, _ *filter.SlotMix) (plugin.Processor, bool, error) {
	if slot != 2 {
		return nil, false, nil
	}

	return host, true, nil
}

func (host *mptQuantizedSlot) GetParameter(parameter int) (float32, bool) {
	host.reads++
	if host.unavailable {
		return 0, false
	}

	if len(host.values) == 0 {
		return 0, parameter == 2
	}

	return float32(math.Round(float64(host.values[len(host.values)-1]))), parameter == 2
}

func TestMPTMQuantizedSlide(t *testing.T) {
	base := mptInstrumentSong(t, 60, 8000)
	base[50] = 6
	fields := append(mptSongFields(), mptOverlay([]byte{0x82, 0x3b, 0xfb, 2, 2, 3, 0xe7, 0, 0, 0, 0}))
	data, _, err := format.LoadFromReader("mptm", bytes.NewReader(mptModule(base, mptBlock("mptm", fields...))))
	if err != nil {
		t.Fatal(err)
	}

	var host mptQuantizedSlot
	player, err := machine.NewMachine(data, settings.UserSettings{SlotHost: &host})
	if err != nil {
		t.Fatal(err)
	}

	for range 7 {
		if err := player.Tick(pullOutput(8000)); err != nil {
			t.Fatal(err)
		}
	}

	if host.reads != 1 || !slices.Equal(host.values, []float32{1.0 / 6, 2.0 / 6, 0.5, 4.0 / 6, 5.0 / 6, 1}) {
		t.Error("quantized slide", host.reads, host.values)
	}
}

type mptVST struct {
	seekVST
	values []float32
}

func (host *mptVST) ResolveVST2(plugin.VST2Identity) (func() (plugin.VST2Instance, error), bool) {
	return func() (plugin.VST2Instance, error) { return host, nil }, true
}

func (host *mptVST) SetParameter(_ int, value float32) error {
	host.values = append(host.values, value)
	return nil
}

func TestMPTMVSTSlide(t *testing.T) {
	base := mptInstrumentSong(t, 60, 8000)
	for _, test := range []struct {
		initial, effective float32
		saved              bool
	}{
		{2, 1, false}, {-1, 0, false}, {float32(math.NaN()), 0, false},
		{float32(math.Inf(1)), 0, false}, {2, 1, true},
	} {
		target := 1 - test.effective
		value := uint16(target * 999)
		fields := append(mptSongFields(), mptOverlay([]byte{0x82, 0x33, 0xfb, 1, byte(value >> 8), byte(value), 0, 0, 0, 0}))
		data, _, err := format.LoadFromReader("mptm", bytes.NewReader(mptModule(base, mptBlock("mptm", fields...))))
		if err != nil {
			t.Fatal(err)
		}

		saved := &filter.SavedPlugin{}
		copy(saved.Type[:], "PtsV")
		if test.saved {
			saved.Data = binary.LittleEndian.AppendUint32(make([]byte, 4), math.Float32bits(test.initial))
		}

		data.(*layout.Song[period.Hertz]).FilterPlugins = map[int]filter.Info{0: {Saved: saved}}
		var host mptVST
		player, err := machine.NewMachine(data, settings.UserSettings{VST2Host: &host})
		if err != nil {
			t.Fatal(err)
		}

		if !test.saved && !player.(machine.PluginControl).SetPluginParameter(1, 0, test.initial) {
			t.Fatal("VST2 parameter write")
		}

		for range 2 {
			if err = player.Tick(pullOutput(8000)); err != nil {
				break
			}
		}

		if err != nil || !slices.Equal(host.values, []float32{test.effective, 0.5, target}) {
			t.Error("VST2 slide", test, host.values, err)
		}
	}
}

func TestMPTMParameterFallback(t *testing.T) {
	base := mptInstrumentSong(t, 60, 8000)
	fields := append(mptSongFields(), mptOverlay([]byte{0x82, 11, 0xfb, 2, 2, 0, 0, 0, 0}))
	data, _, err := format.LoadFromReader("mptm", bytes.NewReader(mptModule(base, mptBlock("mptm", fields...))))
	if err != nil {
		t.Fatal(err)
	}

	for _, unavailable := range []bool{true, false} {
		host := mptQuantizedSlot{unavailable: unavailable}
		player, err := machine.NewMachine(data, settings.UserSettings{SlotHost: &host})
		if err != nil {
			t.Fatal(err)
		}

		if !player.(machine.PluginControl).SetPluginParameter(2, 2, 0.75) {
			t.Fatal("initial parameter write")
		}

		for range 2 {
			if err := player.Tick(pullOutput(8000)); err != nil {
				t.Fatal(err)
			}
		}

		midpoint := float32(0.5)
		if unavailable {
			midpoint = 0.375
		}

		if host.reads != 1 || !slices.Equal(host.values, []float32{0.75, midpoint, 0}) {
			t.Error("parameter fallback", unavailable, host.reads, host.values)
		}
	}
}

func TestMPTMEchoSlide(t *testing.T) {
	base := mptInstrumentSong(t, 60, 8000)
	instrument := binary.LittleEndian.Uint32(base[193:])
	base[instrument+25] = 0
	params := instrument - 24
	binary.LittleEndian.PutUint32(base[params+12:], 0)
	binary.LittleEndian.PutUint32(base[params+16:], 0)
	binary.LittleEndian.PutUint32(base[params+20:], math.Float32bits(0.6))
	load := func(fields []mptField) machine.MachineTicker {
		t.Helper()
		data, _, err := format.LoadFromReader("mptm", bytes.NewReader(mptModule(base, mptBlock("mptm", fields...))))
		if err != nil {
			t.Fatal(err)
		}

		player, err := machine.NewMachine(data, settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		return player
	}

	for _, live := range []bool{false, true} {
		control := load(mptSongFields())
		player := load(append(mptSongFields(), mptOverlay([]byte{0x82, 11, 0xfb, 1, 4, 0, 0, 0, 0})))
		if live && !player.(machine.PluginControl).SetPluginParameter(1, 4, 0.7) {
			t.Fatal("missing Echo pan delay")
		}

		got, want := pullOutput(8000), pullOutput(8000)
		for tick, pan := range []float32{1, 0} {
			if !control.(machine.PluginControl).SetPluginParameter(1, 4, pan) {
				t.Fatal("missing control pan delay")
			}

			if err := control.Tick(want); err != nil {
				t.Fatal(err)
			}

			if err := player.Tick(got); err != nil {
				t.Fatal(err)
			}

			if fmEnergy(want.Stereo.Frames) == 0 || !slices.Equal(got.Stereo.Frames, want.Stereo.Frames) {
				t.Error("Echo pan delay", live, tick, pan)
			}
		}
	}
}

func TestMPTMHostedSlideSeek(t *testing.T) {
	base := mptInstrumentSong(t, 60, 8000)
	fields := append(mptSongFields(), mptOverlay([]byte{0x82, 0x3b, 0xfb, 2, 2, 3, 0xe7, 0, 0, 0, 0}))
	data, _, err := format.LoadFromReader("mptm", bytes.NewReader(mptModule(base, mptBlock("mptm", fields...))))
	if err != nil {
		t.Fatal(err)
	}

	var host mptQuantizedSlot
	player, err := machine.NewMachine(data, settings.UserSettings{SlotHost: &host})
	if err != nil {
		t.Fatal(err)
	}

	seek := player.(machine.SeekControl)
	frames, err := seek.FramesTo(0, 1, 8000, 2)
	if err != nil || frames != 320 || host.reads != 0 || len(host.values) != 0 || host.blocks != 0 {
		t.Fatal("isolated length", frames, err, host.reads, host.values, host.blocks)
	}

	if err := seek.SeekTo(0, 1, 8000, 2); err != nil || host.reads != 0 || !slices.Equal(host.values, []float32{1}) {
		t.Fatal("restored final PCS target", err, host.reads, host.values)
	}
}

func mptTuningFields() []mptField {
	tuning := mptBlock("CTB244RTI",
		mptField{"0", []byte{12, 'J', 'I', '9'}}, mptField{"2", []byte{3, 0}},
		mptField{"RTI1", []byte{0xc4, 0xff}}, mptField{"RTI2", []byte{1, 0}},
		mptField{"RTI3", binary.LittleEndian.AppendUint32(nil, math.Float32bits(1.125))},
		mptField{"RTI4", []byte{120, 0}})
	collection := mptBlock("TC", mptField{"2", tuning})
	return []mptField{{"0", collection}, {"1", []byte{1, 0, 3, 'J', 'I', '9', 7, 0, 7, 0}}}
}

func TestMPTMTuning(t *testing.T) {
	fields := append(mptSongFields(), mptOverlay([]byte{0x82, 3, 0xfc, 1, 0, 0x82, 0x31, 0xfb, 3, 0xe7, 0, 0, 0}))
	base := mptInstrumentSong(t, 61, 8000)
	tuned := mptModule(base, mptBlock("mptm", append(fields, mptTuningFields()...)...))
	play := func(raw []byte, first bool) [][]mixing.StereoFrame {
		t.Helper()
		data, _, err := format.LoadFromReader("", bytes.NewReader(raw))
		if first {
			data, _, err = format.LoadFromReader("mptm", bytes.NewReader(raw), itFeature.Sequence{Index: 0})
		}

		if err != nil {
			t.Fatal(err)
		}

		return renderSequence(t, data, 6)
	}

	got := play(tuned, false)
	want := play(mptModule(mptInstrumentSong(t, 60, 9000), mptBlock("mptm", fields...)), false)
	plain := play(mptModule(base, mptBlock("mptm", fields...)), false)
	first := play(tuned, true)
	if slices.Equal(got[0], plain[0]) || fmEnergy(got[0]) == 0 || fmEnergy(first[0]) != 0 {
		t.Fatal("tuning or second-sequence automation not audible")
	}

	for tick := range want {
		if !slices.Equal(got[tick], want[tick]) {
			t.Fatal("tuned note differs from 9000 Hz", tick)
		}
	}

	missing := append(fields, mptTuningFields()[1])
	if _, _, err := format.LoadFromReader("", bytes.NewReader(mptModule(base, mptBlock("mptm", missing...)))); err == nil {
		t.Fatal("accepted unresolved tuning reference")
	}
}

func TestMPTMWideSampleMap(t *testing.T) {
	fields := append(mptSongFields(), mptTuningFields()...)
	for _, marker := range []string{"XTPM", "MPTX"} {
		base := mptInstrumentSong(t, 61, 8000)
		instrument := int(binary.LittleEndian.Uint32(base[193:]))
		copy(base[instrument+550:], marker)
		for _, size := range []int{120, 119} {
			high := instrument + 554
			module := slices.Insert(slices.Clone(base), high, make([]byte, size)...)
			for _, offset := range []int{197, 201, 205, high + size + 72} {
				binary.LittleEndian.PutUint32(module[offset:], binary.LittleEndian.Uint32(module[offset:])+uint32(size))
			}

			load := func() error {
				_, _, err := format.LoadFromReader("", bytes.NewReader(mptModule(module, mptBlock("mptm", fields...))))
				return err
			}

			if size < 120 {
				if err := load(); err == nil || !strings.Contains(err.Error(), "incomplete sample map") {
					t.Error(marker, "truncated high bytes", err)
				}

				continue
			}

			if err := load(); err != nil {
				t.Fatal(marker, "zero high bytes", err)
			}

			module[high+61] = 1
			if err := load(); err == nil || !strings.Contains(err.Error(), "sample 257") {
				t.Error(marker, "truncated sample number", err)
			}
		}
	}
}

func TestMPTMOriginalTuning(t *testing.T) {
	const original = "->MPT_ORIGINAL_IT<-"
	name := append([]byte{byte(len(original) << 2)}, original...)
	tuning := mptBlock("CTB244RTI", mptField{"0", name}, mptField{"2", []byte{0, 0}},
		mptField{"RTI0", binary.LittleEndian.AppendUint32([]byte{4}, math.Float32bits(1.5))}, mptField{"RTI1", []byte{0, 0}})
	assignments := append([]byte{1, 0, byte(len(original))}, original...)
	assignments = append(assignments, 1, 0, 1, 0)
	fields := append(mptSongFields(), mptField{"0", mptBlock("TC", mptField{"2", tuning})}, mptField{"1", assignments})
	base := mptInstrumentSong(t, 60, 8000)
	data, _, err := format.LoadFromReader("mptm", bytes.NewReader(mptModule(base, mptBlock("mptm", fields...))))
	if err != nil {
		t.Fatal(err)
	}

	if data.(*layout.Song[period.Hertz]).HasTuning(1) {
		t.Error("collection overrode original IT marker")
	}

	base = append(base, "STPMVWSL\x04\x00\x00\x00\x20\x01"...)
	data, _, err = format.LoadFromReader("mptm", bytes.NewReader(mptModule(base, mptBlock("mptm", fields...))))
	if err != nil {
		t.Fatal("original IT assignment in legacy pitch mode", err)
	}

	if data.(*layout.Song[period.Amiga]).HasTuning(1) {
		t.Error("original IT assignment changed Amiga playback")
	}
}

func TestMPTMTuningEncoding(t *testing.T) {
	const utfName = "caf\xc3\xa9"
	for _, test := range []struct {
		name, reference               string
		saved, root, collection, item bool
		invalid                       bool
	}{
		{utfName, "caf\x82", false, false, false, true, false},
		{utfName, "caf\xe9", true, false, true, false, false},
		{utfName, utfName, true, true, false, false, false},
		{"caf\xe9", "caf\xe9", true, true, false, false, true},
	} {
		base := mptInstrumentSong(t, 61, 8000)
		if test.saved {
			base = append(base, "STPMVWSL\x04\x00\x00\x00\x32\x01"...)
		}

		name := append([]byte{byte(len(test.name) << 2)}, test.name...)
		items := []mptField{{"0", name}, {"2", []byte{0, 0}}, {"RTI1", []byte{1, 0}},
			{"RTI0", binary.LittleEndian.AppendUint32([]byte{4}, math.Float32bits(1.125))}}
		flag := mptField{"UTF8", []byte{1}}
		if test.item {
			items = append(items, flag)
		}

		collection := []mptField{{"2", mptBlock("CTB244RTI", items...)}}
		if test.collection {
			collection = append(collection, flag)
		}

		assignments := append([]byte{1, 0, byte(len(test.reference))}, test.reference...)
		assignments = append(assignments, 7, 0, 7, 0)
		fields := append(mptSongFields(), mptField{"0", mptBlock("TC", collection...)}, mptField{"1", assignments})
		if test.root {
			fields = append(fields, mptField{"UTF8Tuning", []byte{1}})
		}

		data, _, err := format.LoadFromReader("mptm", bytes.NewReader(mptModule(base, mptBlock("mptm", fields...))))
		if test.invalid {
			if err == nil || !strings.Contains(err.Error(), "UTF-8") {
				t.Error("invalid UTF-8", err)
			}

			continue
		}

		if err != nil {
			t.Error(test, err)
			continue
		}

		if pitch, found := data.(*layout.Song[period.Hertz]).TunedPeriod(1, 61); !found || pitch != 9000 {
			t.Error(test, pitch, found)
		}
	}
}

func TestMPTMTuningReferences(t *testing.T) {
	base := mptInstrumentSong(t, 61, 8000)
	assignments := []byte("\x02\x00\x03old\x03\x00\x03JI9\x07\x00\x07\x00")
	fields := append(mptSongFields(), mptTuningFields()[0], mptField{"1", assignments})
	load := func() error {
		data, _, err := format.LoadFromReader("mptm", bytes.NewReader(mptModule(base, mptBlock("mptm", fields...))))
		if err == nil {
			if pitch, found := data.(*layout.Song[period.Hertz]).TunedPeriod(1, 61); !found || pitch != 9000 {
				t.Error("assigned tuning", found, pitch)
			}
		}

		return err
	}

	if err := load(); err != nil {
		t.Error("unused name", err)
	}

	assignments[len(assignments)-2] = 3
	if err := load(); err == nil || !strings.Contains(err.Error(), "unresolved tuning") {
		t.Error("unresolved assigned name", err)
	}
}

func TestMPTMUnusedTuning(t *testing.T) {
	base := mptInstrumentSong(t, 60, 8000)
	fields := append(mptSongFields(), mptTuningFields()[0])
	for _, legacy := range []bool{false, true} {
		if legacy {
			base = append(base, "STPMVWSL\x04\x00\x00\x00\x20\x01"...)
		}

		module := mptModule(base, mptBlock("mptm", fields...))
		data, _, err := format.LoadFromReader("mptm", bytes.NewReader(module))
		if err != nil {
			t.Fatal(legacy, err)
		}

		_, amiga := data.(*layout.Song[period.Amiga])
		if legacy != amiga {
			t.Error("unexpected pitch mode", legacy, amiga)
		}
	}

	fields[1].data = []byte("invalid")
	if _, _, err := format.LoadFromReader("mptm", bytes.NewReader(mptModule(base, mptBlock("mptm", fields...)))); err == nil {
		t.Error("accepted malformed unused collection")
	}
}

func TestMPTMBaseSpeed(t *testing.T) {
	const speedOffset = 50
	base := mptInstrumentSong(t, 60, 8000)
	base[speedOffset] = 0
	legacy := slices.Clone(base)
	copy(legacy, "tpm.")
	binary.LittleEndian.PutUint16(legacy[40:], 0x889)
	plain := mptModule(base, mptBlock("mptm"))
	binary.LittleEndian.PutUint16(plain[40:], 0x88e)
	orders := mptModule(base, mptBlock("mptm", mptField{"2", []byte{1, 0, 0, 0}}))
	for name, module := range map[string][]byte{"legacy": legacy, "base": plain, "orders": orders} {
		if _, _, err := format.LoadFromReader("", bytes.NewReader(module)); err == nil || !strings.Contains(err.Error(), "speed") {
			t.Error("invalid inherited speed", name, err)
		}
	}

	sequence := mptBlock("mptSeq", mptField{"l", []byte{1, 0}}, mptField{"a", []byte{0, 0}}, mptField{"s", []byte{2, 0, 0, 0}})
	set := mptBlock("mptSeqC", mptField{"n", []byte{1}}, mptField{"\x00", sequence})
	module := mptModule(base, mptBlock("mptm", mptField{"mptSeqC", set}))
	if data, _, err := format.LoadFromReader("", bytes.NewReader(module)); err != nil || data.GetInitialTempo() != 2 {
		t.Error("overridden speed", err)
	}
}

func TestMPTMBaseOrders(t *testing.T) {
	base := mptInstrumentSong(t, 60, 8000)
	base[192] = 1
	module := mptModule(base, mptBlock("mptm"))
	if _, _, err := format.LoadFromReader("", bytes.NewReader(module)); err == nil {
		t.Error("accepted missing modern sequence")
	}

	binary.LittleEndian.PutUint16(module[40:], 0x88e)
	data, _, err := format.LoadFromReader("", bytes.NewReader(module), itFeature.Sequence{Index: 0})
	if err != nil || !slices.Equal(data.GetOrderList(), []index.Pattern{1}) {
		t.Fatal("base orders", err)
	}

	if _, _, err := format.LoadFromReader("", bytes.NewReader(module), itFeature.Sequence{Index: 1}); err == nil {
		t.Error("accepted second legacy sequence")
	}

	module[192] = 2
	if _, _, err := format.LoadFromReader("", bytes.NewReader(module)); err == nil {
		t.Error("accepted missing pattern")
	}
}

func TestMPTMArpeggio(t *testing.T) {
	checkMPTMArpeggio(t, 60, 8000, []period.Hertz{8000, 9000, 8000})
	checkMPTMArpeggio(t, 61, 8004, []period.Hertz{9005, 10130, 9005})
}

func checkMPTMArpeggio(t *testing.T, key byte, rate uint32, pitches []period.Hertz) {
	t.Helper()
	base := mptInstrumentSong(t, key, rate, 'J'-'@', 0x10)
	checkMPTMArpeggioSong(t, base, pitches)
}

func TestMPTMHeldArpeggio(t *testing.T) {
	base := mptInstrumentSong(t, 60, 8000)
	instrument := binary.LittleEndian.Uint32(base[193:])
	base[instrument+65+2*61] = 0
	rows := []byte{0x81, 3, 60, 1, 0, 0x81, 1, 61, 0, 0x81, 8, 'J' - '@', 0x10, 0}
	base = mptSecondPattern(base, 3, rows)
	checkMPTMArpeggioSong(t, base, []period.Hertz{8000, 8000, 8000, 8000, 8000, 8000, 8000, 9000, 8000})
}

func mptSecondPattern(base []byte, count uint16, rows []byte) []byte {
	instruments := int(binary.LittleEndian.Uint16(base[34:]))
	pointer := binary.Size(itfile.ModuleHeader{}) + 1 + 4*(instruments+2)
	binary.LittleEndian.PutUint32(base[pointer:], uint32(len(base)))
	base = binary.LittleEndian.AppendUint16(base, uint16(len(rows)))
	base = binary.LittleEndian.AppendUint16(base, count)
	base = binary.LittleEndian.AppendUint32(base, 0)
	return append(base, rows...)
}

func checkMPTMArpeggioSong(t *testing.T, base []byte, pitches []period.Hertz) {
	t.Helper()
	base[50] = 3
	fields := append(mptSongFields(), mptTuningFields()...)
	data, _, err := format.LoadFromReader("mptm", bytes.NewReader(mptModule(base, mptBlock("mptm", fields...))))
	if err != nil {
		t.Fatal(err)
	}

	player, err := machine.NewMachine(data, settings.UserSettings{})
	if err != nil {
		t.Fatal(err)
	}

	channels := player.(interface {
		GetChannelPeriod(index.Channel) (period.Hertz, error)
	})
	for tick, want := range pitches {
		if err := player.Tick(pullOutput(8000)); err != nil {
			t.Fatal(err)
		}

		if got, err := channels.GetChannelPeriod(0); err != nil || got != want {
			t.Error("J10", tick, got, want, err)
		}
	}
}

func TestMPTMTunedEnvelope(t *testing.T) {
	for _, test := range []struct {
		flags  byte
		tuned  bool
		enable bool
	}{
		{1, true, false}, {0x81, true, false}, {1, false, false},
		{0, true, false}, {0, true, true}, {0x80, true, true},
	} {
		var command []byte
		if test.enable {
			command = []byte{'S' - '@', 0x7c}
		}

		base := mptInstrumentSong(t, 61, 8000, command...)
		instrument := binary.LittleEndian.Uint32(base[193:])
		envelope := instrument + 304 + 2*uint32(binary.Size(itfile.Envelope{}))
		copy(base[envelope:], []byte{test.flags, 2, 0, 0, 0, 0, 8, 0, 0, 16, 4, 0})
		fields := mptSongFields()
		if test.tuned {
			fields = append(fields, mptTuningFields()...)
		}

		data, _, err := format.LoadFromReader("mptm", bytes.NewReader(mptModule(base, mptBlock("mptm", fields...))))
		if test.tuned && test.flags == 1 {
			if err == nil || !strings.Contains(err.Error(), "tuned pitch envelope") {
				t.Error("unsupported tuned pitch envelope", err)
			}

			continue
		}

		if err != nil {
			t.Fatal(test, err)
		}

		player, err := machine.NewMachine(data, settings.UserSettings{})
		if err != nil {
			t.Fatal(test, err)
		}

		err = player.Tick(pullOutput(8000))
		if test.enable && test.flags == 0 {
			if err == nil || !strings.Contains(err.Error(), "tuned pitch envelope") {
				t.Error("enabled tuned pitch envelope", err)
			}
		} else if err != nil {
			t.Error(test, err)
		}
	}
}

func TestMPTMTunedFinetune(t *testing.T) {
	for _, tuned := range []bool{false, true} {
		for _, held := range []bool{true, false} {
			base := mptInstrumentSong(t, 60, 8000, 'S'-'@', 0x29)
			if held {
				base = mptSecondPattern(base, 3, []byte{0x81, 3, 60, 1, 0, 0x81, 8, 'S' - '@', 0x29, 0, 0})
			}

			fields := mptSongFields()
			if tuned {
				fields = append(fields, mptTuningFields()...)
			}

			data, _, err := format.LoadFromReader("mptm", bytes.NewReader(mptModule(base, mptBlock("mptm", fields...))))
			if err != nil {
				t.Fatal(err)
			}

			player, err := machine.NewMachine(data, settings.UserSettings{})
			for range 3 {
				if err == nil {
					err = player.Tick(pullOutput(8000))
				}
			}

			if tuned && (err == nil || !strings.Contains(err.Error(), "tuned finetune")) || !tuned && err != nil {
				t.Error("S29", tuned, held, err)
			}
		}
	}
}

func TestMPTMFinetuneSwitch(t *testing.T) {
	base := slices.Insert(mptInstrumentSong(t, 60, 8000), 197, 0, 0, 0, 0)
	binary.LittleEndian.PutUint16(base[34:], 2)
	for _, offset := range []int{193, 201, 205, 209} {
		binary.LittleEndian.PutUint32(base[offset:], binary.LittleEndian.Uint32(base[offset:])+4)
	}

	instrument := binary.LittleEndian.Uint32(base[193:])
	sample := binary.LittleEndian.Uint32(base[201:])
	binary.LittleEndian.PutUint32(base[sample+72:], binary.LittleEndian.Uint32(base[sample+72:])+4)
	binary.LittleEndian.PutUint32(base[197:], uint32(len(base)))
	base = append(base, base[instrument:instrument+554]...)
	assignments := []byte("\x02\x00\x03JI9\x07\x00\x13->MPT_ORIGINAL_IT<-\x08\x00\x07\x00\x08\x00")
	fields := append(mptSongFields(), mptTuningFields()[0], mptField{"1", assignments})
	for _, incoming := range []byte{2, 1} {
		rows := []byte{0x81, 3, 60, 3 - incoming, 0, 0x81, 11, 61, incoming, 'S' - '@', 0x29, 0, 0}
		module := mptSecondPattern(slices.Clone(base), 3, rows)
		data, _, err := format.LoadFromReader("mptm", bytes.NewReader(mptModule(module, mptBlock("mptm", fields...))))
		if err != nil {
			t.Fatal(err)
		}

		player, err := machine.NewMachine(data, settings.UserSettings{})
		for range 3 {
			if err == nil {
				err = player.Tick(pullOutput(8000))
			}
		}

		if incoming == 1 {
			if err == nil || !strings.Contains(err.Error(), "tuned finetune") {
				t.Error("incoming tuned S29", err)
			}
		} else if err != nil {
			t.Error("incoming untuned S29", err)
		} else {
			instruments := data.(*layout.Song[period.Hertz]).Instruments
			if instruments[0].GetFinetune() != 0 || instruments[1].GetFinetune() != 4 {
				t.Error("S29 changed the wrong instrument")
			}
		}
	}
}

func TestMPTMFinishedTuning(t *testing.T) {
	fields := append(mptSongFields(), mptTuningFields()...)
	for _, command := range []byte{'E', 'F', 'G', 'H', 'U'} {
		base := mptInstrumentSong(t, 60, 8000)
		sample := binary.LittleEndian.Uint32(base[197:])
		base[sample+18] = 1
		base = mptSecondPattern(base, 3, []byte{0x81, 3, 60, 1, 0, 0x81, 8, command - '@', 0x47, 0, 0})
		data, _, err := format.LoadFromReader("mptm", bytes.NewReader(mptModule(base, mptBlock("mptm", fields...))))
		if err != nil {
			t.Fatal(err)
		}

		player, err := machine.NewMachine(data, settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		for tick := range 4 {
			if err := player.Tick(pullOutput(8000)); err != nil {
				t.Error("finished tuned sample", string(command), tick, err)
				break
			}
		}
	}
}

func TestMPTMTunedVibrato(t *testing.T) {
	fields := append(mptSongFields(), mptTuningFields()...)
	for _, command := range []byte{'H', 'U', 0} {
		base := mptInstrumentSong(t, 60, 8000, command-'@', 0x47)
		if command == 0 {
			base = mptInstrumentSong(t, 60, 8000)
			sample := binary.LittleEndian.Uint32(base[197:])
			base[sample+76], base[sample+77], base[sample+78] = 4, 7, 255
		}

		data, _, err := format.LoadFromReader("mptm", bytes.NewReader(mptModule(base, mptBlock("mptm", fields...))))
		if err == nil {
			var player machine.MachineTicker
			player, err = machine.NewMachine(data, settings.UserSettings{})
			for range 2 {
				if err == nil {
					err = player.Tick(pullOutput(8000))
				}
			}
		}

		if err == nil || !strings.Contains(err.Error(), "tuned vibrato") {
			t.Error(command, err)
		}
	}
}

func TestMPTMTunedPortamento(t *testing.T) {
	fields := append(mptSongFields(), mptTuningFields()...)
	for _, command := range []byte{'E', 'F', 'G'} {
		base := mptInstrumentSong(t, 60, 8000, command-'@', 1)
		data, _, err := format.LoadFromReader("mptm", bytes.NewReader(mptModule(base, mptBlock("mptm", fields...))))
		if err != nil {
			t.Fatal(err)
		}

		player, err := machine.NewMachine(data, settings.UserSettings{})
		for range 2 {
			if err == nil {
				err = player.Tick(pullOutput(8000))
			}
		}

		if err == nil || !strings.Contains(err.Error(), "tuned portamento") {
			t.Error(string(command), err)
		}
	}
}

func TestMPTMParameterWrite(t *testing.T) {
	for _, slot := range []byte{1, 2} {
		base := mptInstrumentSong(t, 60, 8000)
		fields := append(mptSongFields(), mptOverlay([]byte{0x81, 11, 0xfc, slot, 5, 0, 0, 0, 0}))
		data, _, err := format.LoadFromReader("mptm", bytes.NewReader(mptModule(base, mptBlock("mptm", fields...))))
		if err != nil {
			t.Fatal(err)
		}

		player, err := machine.NewMachine(data, settings.UserSettings{})
		if err != nil {
			t.Fatal(err)
		}

		output := pullOutput(8000)
		if !player.(machine.PluginControl).SetPluginParameter(1, 0, 0) {
			t.Fatal("missing Echo processor")
		}

		err = player.Tick(output)
		if slot == 1 {
			if err == nil || !strings.Contains(err.Error(), "slot 1 parameter 5") {
				t.Error("rejected Echo parameter", err)
			}
		} else if err != nil || fmEnergy(output.Stereo.Frames) != 0 {
			t.Error("missing slot did not consume note", err)
		}
	}
}

func TestMPTMRatioTables(t *testing.T) {
	fields := append(mptSongFields(), mptOverlay([]byte{0x82, 3, 0xfc, 1, 0, 0, 0, 0}), mptTuningFields()[1])
	load := func(kind byte, ratios []float32) ([]mixing.StereoFrame, error) {
		t.Helper()
		raw := []byte{byte(len(ratios) << 2)}
		for _, ratio := range ratios {
			raw = binary.LittleEndian.AppendUint32(raw, math.Float32bits(ratio))
		}

		items := []mptField{{"0", []byte{12, 'J', 'I', '9'}}, {"2", []byte{kind, 0}}, {"RTI0", raw}, {"RTI1", []byte{0xff, 0xff}}}
		if kind == 1 {
			items = append(items, mptField{"RTI3", binary.LittleEndian.AppendUint32(nil, math.Float32bits(2))}, mptField{"RTI4", []byte{4, 0}})
		}

		collection := mptField{"0", mptBlock("TC", mptField{"2", mptBlock("CTB244RTI", items...)})}
		module := mptModule(mptInstrumentSong(t, 61, 8000), mptBlock("mptm", append(fields, collection)...))
		data, _, err := format.LoadFromReader("mptm", bytes.NewReader(module))
		if err != nil {
			return nil, err
		}

		return renderSequence(t, data, 1)[0], nil
	}

	explicit, err := load(0, []float32{0.5625, 1, 1.125})
	if err != nil {
		t.Fatal(err)
	}

	repeated, err := load(1, []float32{0.5625, 1})
	if err != nil || !slices.Equal(explicit, repeated) || fmEnergy(repeated) == 0 {
		t.Fatal("group did not repeat from the minimum note", err)
	}

	for _, invalid := range [][]float32{nil, {0}, {-1}, {float32(math.NaN())}, {float32(math.Inf(1))}} {
		if _, err := load(0, invalid); err == nil {
			t.Error("accepted invalid tuning ratios", invalid)
		}
	}
}

func TestMPTMUnsupported(t *testing.T) {
	base := timingIT(t, 150)
	pointer := binary.LittleEndian.Uint32(base[193:])
	for encoding, want := range map[byte]string{0x80: "external sample 1", 0x40: "FM sample 1"} {
		base[pointer+46] = encoding
		module := mptModule(base, mptBlock("mptm", mptField{"mptSeqC", mptSequences()}))
		if _, _, err := format.LoadFromReader("", bytes.NewReader(module)); err == nil || !strings.Contains(err.Error(), want) {
			t.Error(want, err)
		}
	}

	base[pointer+46] = 1
	for _, field := range []mptField{{"unknown", nil}, {"2", []byte{1, 0, 0, 1}}, {"2", []byte{2, 0, 0, 0}}} {
		module := mptModule(base, mptBlock("mptm", field))
		if _, _, err := format.LoadFromReader("", bytes.NewReader(module)); err == nil {
			t.Error("accepted unsupported data", field)
		}
	}
}

func TestMPTMLegacy(t *testing.T) {
	base := timingIT(t, 150)
	copy(base, "tpm.")
	binary.LittleEndian.PutUint16(base[40:], 0x889)
	const headerSize = 192
	const wideSize = 10
	wide := slices.Insert(slices.Clone(base), headerSize, make([]byte, wideSize-1)...)
	binary.LittleEndian.PutUint16(wide[40:], 0x88d)
	binary.LittleEndian.PutUint32(wide[headerSize+2:], 1)
	for _, offset := range []int{headerSize + wideSize, headerSize + wideSize + 4, headerSize + wideSize + 8 + 72} {
		binary.LittleEndian.PutUint32(wide[offset:], binary.LittleEndian.Uint32(wide[offset:])+wideSize-1)
	}

	wide = binary.LittleEndian.AppendUint32(append(wide, mptBlock("mptm")...), uint32(len(wide)))
	for _, module := range [][]byte{base, wide} {
		for _, hint := range []string{"", "mptm"} {
			data, loader, err := format.LoadFromReader(hint, bytes.NewReader(module))
			if err != nil || loader != it.MPTM || !slices.Equal(data.GetOrderList(), []index.Pattern{0}) || fmEnergy(renderSequence(t, data, 1)[0]) == 0 {
				t.Error(hint, len(module), err)
			}
		}
	}
}

func TestMPTMSampleEncoding(t *testing.T) {
	const frames = 32
	base := mptInstrumentSong(t, 60, 8000)
	sample := binary.LittleEndian.Uint32(base[197:])
	pointer := binary.LittleEndian.Uint32(base[sample+72:])
	base = base[:pointer+frames]
	binary.LittleEndian.PutUint32(base[sample+48:], frames)
	fields := append(mptSongFields(), mptOverlay([]byte{0x82, 3, 0xfc, 1, 0, 0, 0, 0}))
	for _, test := range []struct {
		flags, conversion byte
		problem           string
	}{
		{1, 1, ""},
		{0, 1, "missing sample data"},
		{1, 0xff, "ADPCM"},
	} {
		base[sample+18], base[sample+46] = test.flags, test.conversion
		module := mptModule(base, mptBlock("mptm", fields...))
		data, _, err := format.LoadFromReader("", bytes.NewReader(module))
		if test.problem == "" {
			if err != nil || fmEnergy(renderSequence(t, data, 1)[0]) == 0 {
				t.Error("signed PCM", err)
			}

			continue
		}

		if err == nil || !strings.Contains(err.Error(), test.problem) {
			t.Error(test.problem, err)
		}
	}
}

func TestMPTMSamplePointer(t *testing.T) {
	base := mptInstrumentSong(t, 60, 8000)
	sample := binary.LittleEndian.Uint32(base[197:])
	for _, legacy := range []bool{false, true} {
		module := mptModule(base, mptBlock("mptm", mptSongFields()...))
		if legacy {
			module = slices.Clone(base)
			copy(module, "tpm.")
			binary.LittleEndian.PutUint16(module[40:], 0x889)
		}

		for _, pointer := range []uint32{0, 1, 208, sample, uint32(len(base))} {
			binary.LittleEndian.PutUint32(module[sample+72:], pointer)
			if _, _, err := format.LoadFromReader("", bytes.NewReader(module)); err == nil || !strings.Contains(err.Error(), "sample data pointer 1") {
				t.Error("invalid sample data", legacy, pointer, err)
			}
		}

		binary.LittleEndian.PutUint32(module[sample+48:], 0)
		binary.LittleEndian.PutUint32(module[sample+72:], 0)
		module[sample+18] = 1
		if _, _, err := format.LoadFromReader("", bytes.NewReader(module)); err != nil {
			t.Error("zero-length sample", legacy, err)
		}
	}
}

func TestMPTMSampleOverlap(t *testing.T) {
	base := mptInstrumentSong(t, 60, 8000)
	sample := binary.LittleEndian.Uint32(base[197:])
	pattern := binary.LittleEndian.Uint32(base[201:])
	load := func() error {
		module := mptModule(base, mptBlock("mptm", mptSongFields()...))
		_, _, err := format.LoadFromReader("mptm", bytes.NewReader(module))
		return err
	}

	for _, pointer := range []uint32{209, 225, sample - 1, sample + 80, pattern + 8, binary.LittleEndian.Uint32(base[193:]) + 1} {
		binary.LittleEndian.PutUint32(base[sample+72:], pointer)
		if err := load(); err == nil || !strings.Contains(err.Error(), "sample 1 overlaps") {
			t.Error("accepted overlapping PCM", pointer, err)
		}
	}

	base = slices.Insert(base, int(sample), make([]byte, 64)...)
	for _, offset := range []int{197, 201, 205} {
		binary.LittleEndian.PutUint32(base[offset:], binary.LittleEndian.Uint32(base[offset:])+64)
	}

	binary.LittleEndian.PutUint32(base[sample+64+72:], sample)
	if err := load(); err != nil {
		t.Fatal("payload ends at header", err)
	}

	binary.LittleEndian.PutUint32(base[sample+64+72:], sample+1)
	if err := load(); err == nil || !strings.Contains(err.Error(), "sample 1 overlaps") {
		t.Error("one-byte overlap", err)
	}
}

func TestMPTMOrphanedLegacyTuning(t *testing.T) {
	for _, tail := range [][]byte{[]byte("HSCT\x01\x00\x00\x00"), mptBlock("TC")} {
		ordinary := timingIT(t, 150)
		if _, loader, err := format.LoadFromReader("", bytes.NewReader(append(ordinary, tail...))); err != nil || loader != it.IT {
			t.Error("ordinary IT", err)
		}

		for _, signature := range []string{"tpm.", "IMPM"} {
			base := timingIT(t, 150)
			copy(base, signature)
			binary.LittleEndian.PutUint16(base[40:], 0x889)
			binary.LittleEndian.PutUint16(base[42:], 0x888)
			for _, properties := range []string{"", "STPM..TD\x02\x00\x90\x01"} {
				module := append(append(slices.Clone(base), properties...), tail...)
				if _, _, err := format.LoadFromReader("", bytes.NewReader(module)); err == nil || !strings.Contains(err.Error(), "MPTM") {
					t.Error("missing tuning footer", signature, properties, string(tail[:4]), err)
				}
			}

			property := binary.LittleEndian.AppendUint16([]byte("STPMTEST"), uint16(len(tail)))
			module := append(base, append(property, tail...)...)
			if _, _, err := format.LoadFromReader("", bytes.NewReader(module)); err != nil {
				t.Error("embedded property value", signature, err)
			}
		}
	}
}

func TestMPTMLegacyTuning(t *testing.T) {
	for _, signature := range []string{"tpm.", "IMPM"} {
		for _, version := range []uint16{0x888, 0x889, 0x88a, 0x88c} {
			base := timingIT(t, 150)
			copy(base, signature)
			load := func(tail []byte) error {
				module := mptModule(base, tail)
				binary.LittleEndian.PutUint16(module[40:], version)
				_, _, err := format.LoadFromReader("", bytes.NewReader(module))
				return err
			}

			for _, tail := range [][]byte{[]byte("HSCT\x01\x00\x00\x00"), mptBlock("TC")} {
				for size := 1; size <= len(tail); size++ {
					if err := load(tail[:size]); err == nil || !strings.Contains(err.Error(), "MPTM") {
						t.Error(signature, version, size, string(tail[:4]), err)
						break
					}
				}
			}

			if version <= 0x889 {
				for _, other := range []string{"HSX", "2Z"} {
					if err := load([]byte(other)); err != nil {
						t.Error("unrelated data", signature, version, other, err)
					}
				}
			}
		}
	}
}

func TestMPTMLegacyValidation(t *testing.T) {
	for _, version := range []uint16{0x888, 0x889} {
		base := timingIT(t, 150)
		copy(base, "tpm.")
		binary.LittleEndian.PutUint16(base[40:], version)
		pointer := binary.LittleEndian.Uint32(base[193:])
		for encoding, want := range map[byte]string{0x80: "external sample 1", 0x40: "FM sample 1"} {
			base[pointer+46] = encoding
			if _, _, err := format.LoadFromReader("", bytes.NewReader(base)); err == nil || !strings.Contains(err.Error(), want) {
				t.Error(version, want, err)
			}
		}

		base[pointer+46] = 1
		base[192] = 7
		if _, _, err := format.LoadFromReader("mptm", bytes.NewReader(base)); err == nil || !strings.Contains(err.Error(), "pattern 7") {
			t.Error(version, "missing pattern", err)
		}
	}
}

func TestMPTMInvalidPattern(t *testing.T) {
	base := mptInstrumentSong(t, 61, 8000)
	for _, events := range [][]byte{
		{0, 0, 0}, {0, 0, 0, 0, 0}, {0x82, 3, 61, 1, 0, 0, 0, 0},
		{0x82, 0x40}, {0x82, 0x3f, 0xfc}, {0x83, 3, 0xfc, 1, 0, 0, 0, 0},
		{0x82, 0x33, 0xfb, 1, 3, 0xe8, 0, 0, 0, 0},
	} {
		fields := append(mptSongFields(), mptOverlay(events))
		module := mptModule(base, mptBlock("mptm", fields...))
		if _, _, err := format.LoadFromReader("", bytes.NewReader(module)); err == nil || !strings.Contains(err.Error(), "MPTM pattern") {
			t.Error("invalid overlay", events, err)
		}
	}
}

func TestMPTMPipe(t *testing.T) {
	for _, extended := range []bool{false, true} {
		base := timingIT(t, 150)
		module := append(base, "STPM..TD\x02\x00\x90\x01"...)
		loader, bpm := it.IT, 400
		if extended {
			module = mptModule(base, mptBlock("mptm", mptField{"mptSeqC", mptSequences()}))
			loader, bpm = it.MPTM, 100
		}

		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}

		written := make(chan error, 1)
		go func() {
			defer writer.Close()
			_, err := writer.Write(module)
			written <- err
		}()
		data, err := loader.LoadFromReader(reader, nil)
		reader.Close()
		writeErr := <-written
		if err != nil || writeErr != nil {
			t.Error("pipe", extended, err, writeErr)
			continue
		}

		if data.GetInitialBPM() != bpm {
			t.Error("pipe tempo", data.GetInitialBPM(), bpm)
		}
	}
}

func TestMPTMDetection(t *testing.T) {
	plain := append(timingIT(t, 150), "STPMTEST\x08\x00228\x04mptm..TD\x02\x00\x90\x01"...)
	if data, loader, err := format.LoadFromReader("", bytes.NewReader(plain)); err != nil || loader != it.IT || data.GetInitialBPM() != 400 {
		t.Fatal("ordinary IT with tempo extension", err)
	}

	if _, _, err := format.LoadFromReader("mptm", bytes.NewReader(plain)); err == nil {
		t.Fatal("accepted ordinary IT as MPTM")
	}

	for _, version := range []uint16{0x900, 0x891} {
		binary.LittleEndian.PutUint16(plain[40:], version)
		for _, hint := range []string{"", "it"} {
			if _, loader, err := format.LoadFromReader(hint, bytes.NewReader(plain)); err != nil || loader != it.IT {
				t.Error(version, hint, "IT without MPTM tail", err)
			}
		}

		if _, _, err := format.LoadFromReader("mptm", bytes.NewReader(plain)); err == nil {
			t.Error("accepted IT without MPTM tail", version)
		}
	}

	binary.LittleEndian.PutUint16(plain[40:], 0x888)
	binary.LittleEndian.PutUint16(plain[42:], 0x888)
	if data, loader, err := format.LoadFromReader("", bytes.NewReader(plain)); err != nil || loader != it.IT || data.GetInitialBPM() != 400 {
		t.Error("ordinary legacy IT compatibility", err)
	}

	module := mptModule(plain, mptBlock("mptm", mptField{"mptSeqC", mptSequences()}))
	if _, err := it.IT.LoadFromReader(bytes.NewBuffer(module), nil); err == nil {
		t.Error("accepted MPTM through the streaming IT decoder")
	}

	for _, magic := range []string{"IMPM", "tpm."} {
		module := timingIT(t, 150)
		copy(module, magic)
		binary.LittleEndian.PutUint16(module[40:], 0x891)
		offset := len(module)
		module = append(module, "228\x04mptm"...)
		module = binary.LittleEndian.AppendUint32(module, uint32(offset))
		for _, hint := range []string{"", "mptm"} {
			if _, _, err := format.LoadFromReader(hint, bytes.NewReader(module)); err == nil || !strings.Contains(err.Error(), "MPTM") {
				t.Errorf("%s hint %q: expected incomplete MPTM error, got %v",
					magic,
					hint,
					err)
			}
		}
	}
}
