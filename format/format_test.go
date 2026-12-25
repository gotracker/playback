package format

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gotracker/playback/format/mod"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/load/modconv"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"
)

type testProbe struct {
	Format
	name  string
	calls *[]string
}

func (probe *testProbe) LoadFromReader(reader io.Reader, _ []feature.Feature) (song.Data, error) {
	*probe.calls = append(*probe.calls, probe.name)
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}

	if string(data) == probe.name || probe.name == "mod" && (string(data) == "unic" || string(data) == "nru") {
		return nil, nil
	}

	return nil, errors.New(probe.name)
}

func TestFormatProbeOrder(t *testing.T) {
	original := supportedFormats
	t.Cleanup(func() { supportedFormats = original })
	var calls []string
	entry := func(name string, suffixes ...string) formatEntry {
		return formatEntry{suffixes: suffixes, loader: &testProbe{name: name, calls: &calls}}
	}

	supportedFormats = []formatEntry{
		entry("xtracker", "dmf"),
		entry("dsik", "dsm"),
		entry("asylum", "amf"),
		entry("dsmi", "amf", "dmf"),
		entry("dynamic", "dsm"),
		entry("unic", "unic"),
		entry("nru", "nru"),
		entry("mod", "mod"),
	}

	for _, test := range []struct {
		hint, content string
		want          []string
	}{
		{"AmF", "dsmi", []string{"asylum", "dsmi"}},
		{".dMF", "dsmi", []string{"xtracker", "dsmi"}},
		{"DsM", "dynamic", []string{"dsik", "dynamic"}},
		{"AMF", "asylum", []string{"asylum"}},
		{"MOD", "unic", []string{"mod"}},
	} {
		calls = nil
		reader := bytes.NewReader([]byte("prefix" + test.content))
		if _, err := reader.Seek(6, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		_, _, err := LoadFromReader(test.hint, reader)
		if err != nil || !slices.Equal(calls, test.want) {
			t.Fatalf("hint %s: %v, %v",
				test.hint,
				calls,
				err)
		}
	}

	path := filepath.Join(t.TempDir(), "ambiguous.mod")
	for _, content := range []string{"unic", "nru", "mod"} {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}

		for attempt := range 8 {
			calls = nil
			_, file, err := Load(path)
			if err != nil || file.(*testProbe).name != content {
				t.Fatalf("attempt %d path %s: %v, %v",
					attempt,
					content,
					calls,
					err)
			}

			order := slices.Clone(calls)
			calls = nil
			_, stream, err := LoadFromReader("", bytes.NewReader([]byte(content)))
			if err != nil || file != stream || !slices.Equal(calls, order) {
				t.Fatalf("attempt %d stream %s: %v, %v",
					attempt,
					content,
					calls,
					err)
			}
		}
	}

	reader := bytes.NewReader([]byte("unsupported"))
	if _, _, err := LoadFromReader("amf", reader); err == nil || err.Error() != "asylum" || reader.Len() != len("unsupported") {
		t.Fatalf("failed explicit probe: %v, %d bytes remaining",
			err,
			reader.Len())
	}
}

type failedRewind struct{ *bytes.Reader }

func (reader failedRewind) Seek(offset int64, whence int) (int64, error) {
	if whence == io.SeekStart {
		return 0, io.ErrClosedPipe
	}

	return reader.Reader.Seek(offset, whence)
}

type positionOnlyReader struct{ io.ReadSeeker }

func (reader positionOnlyReader) Seek(offset int64, whence int) (int64, error) {
	if offset != 0 || whence != io.SeekCurrent {
		return 0, io.ErrClosedPipe
	}

	return reader.ReadSeeker.Seek(offset, whence)
}

func TestFormatProbeMOD(t *testing.T) {
	path := filepath.Join("..", "test", "ode_to_protracker.mod")
	file, loader, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	for _, hint := range []string{"", "MoD", ".MOD", "fst", ".FsT"} {
		reader := bytes.NewReader(append([]byte("prefix"), raw...))
		if _, err := reader.Seek(6, io.SeekStart); err != nil {
			t.Fatal(err)
		}

		stream, detected, err := LoadFromReader(hint, reader)
		if err != nil || detected != loader || stream.GetName() != file.GetName() || stream.GetNumChannels() != file.GetNumChannels() || stream.NumInstruments() != file.NumInstruments() || !slices.Equal(stream.GetOrderList(), file.GetOrderList()) {
			t.Fatalf("hint %q: path %T and stream %T differ: %v",
				hint,
				loader,
				detected,
				err)
		}
	}

	renamed := filepath.Join(t.TempDir(), "renamed.fst")
	if err := os.WriteFile(renamed, raw, 0600); err != nil {
		t.Fatal(err)
	}

	if data, detected, err := Load(renamed); err != nil || detected != mod.MOD || data.GetName() != file.GetName() {
		t.Fatalf("renamed MOD: %T, %v",
			detected,
			err)
	}

	if _, _, err := LoadFromReader("fst", bytes.NewReader([]byte("unrelated"))); err == nil {
		t.Error("accepted unrelated data as ProTracker")
	}

	if _, _, err := LoadFromReader("", failedRewind{bytes.NewReader(raw)}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("rewind error: %v",
			err)
	}
}

func TestComposer667(t *testing.T) {
	const patternStart = 772 + 1 + 64*11
	raw := make([]byte, patternStart)
	copy(raw, "gf")
	copy(raw[2:], bytes.Repeat([]byte{' '}, 512))
	raw[514], raw[515] = 6, 1
	for number := range 128 {
		binary.LittleEndian.PutUint16(raw[516+number*2:], uint16(number*32))
	}

	copy(raw[773:], []byte{1, 0x21, 0, 0xf0, 1, 0, 0x22, 0, 0xf0, 1, 0})
	raw = append(raw, 0xfe, 0, 0, 0, 0x40, 17, 0x47, 0xfe, 17, 0, 0xfd, 17, 11, 0xff, 2, 0xfb, 0xff, 0)
	for _, hint := range []string{"", ".667"} {
		loaded, _, err := LoadFromReader(hint, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}

		data := loaded.(*layout.Song)
		first := data.Patterns[0][0].(layout.Row)
		patch := data.Instruments[0].Inst.(*instrument.OPL2)
		if data.NumChannels != 18 || data.InitialBPM != 150 || data.ChannelSettings[17].OutputChannelNum != 17 || first[0].Note != 0x40 || first[17].Note != 0x47 || first[17].Volume != 52 || first[17].Instrument != 1 || patch.Carrier.FrequencyMultiplier != 2 || data.Patterns[0][2].(layout.Row)[0].Command != 3 {
			t.Fatal("incorrect Composer 667 bank, patch or event mapping")
		}
	}

	for _, end := range []int{772, patternStart, len(raw) - 1} {
		if _, _, err := LoadFromReader("667", bytes.NewReader(raw[:end])); err == nil {
			t.Fatalf("accepted truncation at %d", end)
		}
	}
}

func renderFMImport(t *testing.T, data song.Data, ticks int) []mixing.StereoFrame {
	t.Helper()
	var user settings.UserSettings
	user.Reset()
	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	out := sampler.NewSampler(24000, 2, 1, nil)
	out.Stereo = &mixing.StereoMixer{}
	var frames []mixing.StereoFrame
	for range ticks {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		frames = append(frames, out.Stereo.Frames...)
	}

	if !slices.ContainsFunc(frames, func(frame mixing.StereoFrame) bool { return frame != (mixing.StereoFrame{}) }) {
		t.Fatal("silent FM import")
	}

	return frames
}

func TestComposer667BothBanks(t *testing.T) {
	const patternStart = 772 + 1 + 64*11
	raw := make([]byte, patternStart)
	copy(raw, "gf")
	copy(raw[2:], bytes.Repeat([]byte{' '}, 512))
	raw[514], raw[515] = 6, 1
	for number := range 128 {
		binary.LittleEndian.PutUint16(raw[516+number*2:], uint16(number*128))
	}

	copy(raw[773:], []byte{1, 0x21, 10, 0xf0, 1, 0, 0x22, 10, 0xf0, 1, 0})
	for lane := range byte(18) {
		raw = append(raw, 0xfe, lane, 0, lane, 0x40+lane%12)
	}

	raw = append(raw, 0xff, 0)
	loaded, _, err := LoadFromReader("", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	full := renderFMImport(t, data, 3)
	for _, lane := range []int{0, 17} {
		data.ChannelSettings[lane].Muted = true
		control := renderFMImport(t, data, 3)
		data.ChannelSettings[lane].Muted = false
		if slices.Equal(full, control) {
			t.Fatalf("channel %d made no contribution", lane)
		}
	}
}

func TestC67(t *testing.T) {
	const patternStart = 2978
	raw := make([]byte, patternStart)
	raw[0] = 3
	copy(raw[1699:], bytes.Repeat([]byte{0xff}, 255))
	copy(raw[1346:], []byte{1, 0x21, 10, 0xf0, 1, 0, 0x22, 10, 0xf0, 1, 0})
	raw[422], raw[430] = 8, 8
	for lane := range byte(13) {
		raw = append(raw, lane, 0x20, lane)
	}

	raw = append(raw, 0x40, 1, 0x24, 15, 0x40, 1, 0x60)
	for number := range 128 {
		binary.LittleEndian.PutUint32(raw[2466+number*4:], uint32(len(raw)-patternStart))
	}

	raw = append(raw, 128, 150, 175, 200, 128, 106, 81, 56)
	for _, hint := range []string{"", ".C67"} {
		loaded, _, err := LoadFromReader(hint, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}

		data := loaded.(*layout.Song)
		first := data.Patterns[0][0].(layout.Row)
		second := data.Patterns[0][1].(layout.Row)
		if data.NumChannels != 13 || data.InitialBPM != 143 || first[3].Note != 0x40 || first[3].Volume != 16 || first[4].Instrument != 33 || first[4].Volume != 40 || first[12].Volume != 61 || second[4].Volume != 64 || second[0].Command != 3 {
			t.Fatal("incorrect C67 channel, timing or level conversion")
		}

		if !data.Instruments[32].Inst.(*instrument.OPL2).ChannelDetune || data.ChannelSettings[7].OutputChannelNum != 3 {
			t.Fatal("missing C67 channel detune")
		}

		full := renderFMImport(t, data, 3)
		for _, lane := range []int{2, 7, 12} {
			data.ChannelSettings[lane].Muted = true
			control := renderFMImport(t, data, 3)
			data.ChannelSettings[lane].Muted = false
			if slices.Equal(full, control) {
				t.Fatalf("C67 channel %d made no contribution", lane)
			}
		}
	}

	if _, _, err := LoadFromReader("c67", bytes.NewReader(raw[:len(raw)-1])); err == nil {
		t.Fatal("accepted a short PCM bank")
	}
}

func TestFMTracker(t *testing.T) {
	raw := make([]byte, 218)
	copy(raw, "FMTracker\x01\x01")
	for lane := range 8 {
		copy(raw[71+lane*19:], []byte{0x21, 0x21, 0x3f, 0, 0xf0, 0xf0, 1, 1, 0, 0, 1})
	}

	raw[215], raw[216] = 2, 1
	raw = append(raw, 7, 7, 2, 3, 7)
	for lane := range byte(8) {
		raw = append(raw, 49+lane, 0x80, 1)
	}

	for _, hint := range []string{"", "fmt"} {
		loaded, _, err := LoadFromReader(hint, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}

		data := loaded.(*layout.Song)
		if data.NumChannels != 8 || data.InitialBPM != 45 || data.Timing.Fraction != 5000 || data.InitialTempo != 2 || data.Patterns[0][2].(layout.Row)[7].Info != 3 || data.Patterns[1][2].(layout.Row)[7].Info != 2 {
			t.Fatal("incorrect FM Tracker timing or pattern reuse")
		}

		for lane, cell := range data.Patterns[0][0].(layout.Row) {
			if cell.Instrument != byte(lane+1) || !data.Instruments[lane].Inst.(*instrument.OPL2).ZeroHzStop {
				t.Fatalf("invalid FM Tracker patch %d", lane)
			}
		}

		stopped := renderFMImport(t, data, 6)
		for _, sample := range data.Instruments {
			sample.Inst.(*instrument.OPL2).ZeroHzStop = false
		}

		ordinary := renderFMImport(t, data, 6)
		const held = 4 * (24000 * 5 / 91)
		if len(stopped) != 6*(24000*5/91) || !slices.Equal(stopped[:held], ordinary[:held]) || slices.Equal(stopped[held:], ordinary[held:]) {
			t.Fatal("expected the same sustained note and a distinct 0 Hz stop")
		}
	}
}

func TestSoundtrackerProbe(t *testing.T) {
	const (
		headerSize  = 600
		patternSize = 1024
		songLength  = 470
		orders      = 472
	)

	raw := make([]byte, headerSize+2*patternSize)
	copy(raw, "Early song")
	copy(raw[20:], "ST-01:lead")
	raw[43], raw[45], raw[47], raw[49] = 4, 64, 2, 3
	raw[songLength], raw[songLength+1], raw[orders+1] = 2, 120, 1
	copy(raw[headerSize:], []byte{1, 0xac, 0x11, 0x37})
	copy(raw[headerSize+patternSize:], []byte{1, 0x53, 0x12, 0x02})
	raw = append(raw, 0, 0, 32, 64, 96, 32, 64, 96)

	for _, hint := range []string{"", "m15", ".STK"} {
		data, _, err := LoadFromReader(hint, bytes.NewReader(raw))
		if err != nil {
			t.Errorf("hint %q: %v",
				hint,
				err)
			continue
		}

		if data.GetNumChannels() != 4 || len(data.GetOrderList()) != 2 || data.GetOrderList()[1] != 1 {
			t.Fatalf("hint %q: incorrect channels or orders", hint)
		}

		inst, _ := data.GetInstrument(1, 48)
		if inst == nil {
			t.Fatal("missing first instrument")
		}

		decoded := inst.GetData().(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
		first, err := decoded.Sample.Read()
		if err != nil || decoded.Sample.Length() != 6 || first.Get(0) != 0.25 {
			t.Fatalf("hint %q: wrong loop start or sample length", hint)
		}
	}

	path := filepath.Join(t.TempDir(), "renamed.bin")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}

	if _, _, err := Load(path); err != nil {
		t.Errorf("content probe: %v", err)
	}

	for _, test := range []struct {
		name   string
		offset int
		value  byte
	}{
		{"volume", 45, 65}, {"loop", 47, 4}, {"orders", songLength, 129},
		{"empty", songLength, 0}, {"missingPattern", orders + 1, 2},
		{"invalidCell", headerSize, 0x10}, {"invalidPeriod", headerSize, 0x0e},
	} {
		damaged := slices.Clone(raw)
		damaged[test.offset] = test.value
		if _, _, err := LoadFromReader("", bytes.NewReader(damaged)); err == nil {
			t.Errorf("recognized invalid %s", test.name)
		}
	}

	for _, damaged := range [][]byte{make([]byte, len(raw)), raw[:len(raw)-1], append(slices.Clone(raw), 0)} {
		if _, _, err := LoadFromReader("m15", bytes.NewReader(damaged)); err == nil {
			t.Error("accepted invalid Soundtracker input")
		}
	}

	signed := make([]byte, 1084+patternSize)
	signed[950] = 1
	copy(signed[1080:], "M.K.")
	if _, loader, err := LoadFromReader("", bytes.NewReader(signed)); err != nil || loader != mod.MOD {
		t.Fatalf("signed MOD control: %v", err)
	}

	if _, _, err := LoadFromReader("stk", bytes.NewReader(signed)); err == nil {
		t.Error("accepted signed MOD as an unsigned song")
	}
}

func TestMODUnusedOrders(t *testing.T) {
	const (
		sampleWords  = 42
		sampleVolume = 45
		loopWords    = 49
		songLength   = 950
		secondOrder  = 953
		signature    = 1080
		headerSize   = 1084
		patternSize  = 1024
	)

	pcm := []byte{0x20, 0x60, 0xc0, 0x80}
	module := func(order byte, patterns int, sample []byte) []byte {
		raw := make([]byte, headerSize+patterns*patternSize)
		binary.BigEndian.PutUint16(raw[sampleWords:], uint16(len(sample)/2))
		raw[sampleVolume], raw[loopWords] = 64, 1
		raw[songLength], raw[secondOrder] = 1, order
		copy(raw[signature:], "M.K.")
		copy(raw[headerSize:], []byte{0x01, 0xac, 0x10, 0x00})
		return append(raw, sample...)
	}

	for _, test := range []struct {
		name     string
		order    byte
		patterns int
	}{
		{"control", 0, 1},
		{"unused", 1, 1},
		{"padding", 127, 1},
		{"stored", 1, 2},
		{"storedWithPadding", 127, 2},
		{"storedWithoutOrder", 0, 2},
		{"unlistedPattern", 1, 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			raw := module(test.order, test.patterns, pcm)
			embedded := append([]byte("prefix"), raw...)
			embedded = append(embedded, make([]byte, patternSize)...)
			for _, hint := range []string{"", "mod"} {
				reader := io.NewSectionReader(bytes.NewReader(embedded), int64(len("prefix")), int64(len(raw)))
				data, loader, err := LoadFromReader(hint, reader)
				if err != nil || loader != mod.MOD {
					t.Errorf("hint %q: got loader %T, error %v",
						hint,
						loader,
						err)
					continue
				}

				if orders := data.GetOrderList(); len(orders) != 1 || orders[0] != 0 {
					t.Errorf("hint %q: got orders %v, want [0]",
						hint,
						orders)
				}

				inst, _ := data.GetInstrument(1, 48)
				if inst == nil {
					t.Fatalf("hint %q: missing instrument 1", hint)
				}

				decoded, ok := inst.GetData().(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
				if !ok || decoded == nil || decoded.Sample == nil || decoded.Sample.Channels() != 1 || decoded.Sample.Length() != len(pcm) {
					t.Fatalf("hint %q: expected four mono samples in instrument 1", hint)
				}

				for frame, want := range []float32{0.25, 0.75, -0.5, -1} {
					got, err := decoded.Sample.Read()
					if err != nil || float32(got.Get(0)) != want {
						t.Errorf("hint %q, frame %d: got %v, error %v, want %g",
							hint,
							frame,
							got,
							err,
							want)
					}
				}
			}

			source, err := modconv.ReadSource(bytes.NewBuffer(raw))
			if err != nil {
				t.Fatal(err)
			}

			if len(source.Patterns) != test.patterns || !bytes.Equal(source.Samples[0], pcm) {
				t.Fatalf("got %d patterns and PCM %x, want %d and %x",
					len(source.Patterns),
					source.Samples[0],
					test.patterns,
					pcm)
			}
		})
	}

	t.Run("positionOnly", func(t *testing.T) {
		raw := module(127, 2, pcm)
		source, err := modconv.ReadSource(positionOnlyReader{bytes.NewReader(raw)})
		if err != nil {
			t.Fatal(err)
		}

		if len(source.Patterns) != 2 || !bytes.Equal(source.Samples[0], pcm) {
			t.Fatal("expected both patterns and the complete sample after a failed end seek")
		}
	})

	t.Run("failedPayloadRewind", func(t *testing.T) {
		raw := module(0, 1, pcm)
		if _, err := modconv.ReadSource(failedRewind{bytes.NewReader(raw)}); !errors.Is(err, io.ErrClosedPipe) {
			t.Fatalf("payload rewind: %v", err)
		}
	})

	t.Run("boundedStream", func(t *testing.T) {
		raw := module(1, 2, pcm)
		tail := make([]byte, patternSize)
		stream := bytes.NewBuffer(append(raw, tail...))
		source, err := modconv.ReadSource(io.LimitReader(stream, int64(len(raw))))
		if err != nil {
			t.Fatal(err)
		}

		if !bytes.Equal(source.Samples[0], pcm) || !bytes.Equal(stream.Bytes(), tail) {
			t.Fatal("expected intact PCM and unread trailing data")
		}
	})

	t.Run("wholePatternAmbiguity", func(t *testing.T) {
		longPCM := append(slices.Clone(pcm), make([]byte, patternSize)...)
		full := module(1, 2, longPCM)
		short := full[:len(full)-patternSize]
		want := append(make([]byte, patternSize), pcm...)
		if !bytes.Equal(short, module(1, 1, want)) {
			t.Fatal("expected identical bytes for both layouts")
		}

		source, err := modconv.ReadSource(bytes.NewBuffer(short))
		if err != nil {
			t.Fatal(err)
		}

		if len(source.Patterns) != 1 || !bytes.Equal(source.Samples[0], want) {
			t.Fatal("expected one whole pattern and the complete declared sample bank")
		}
	})

	t.Run("excessPatternData", func(t *testing.T) {
		const maxPatterns = 1 << 8
		raw := module(1, maxPatterns+1, pcm)
		for _, reader := range []io.Reader{bytes.NewReader(raw), io.LimitReader(bytes.NewReader(raw), int64(len(raw)))} {
			if _, err := modconv.ReadSource(reader); err == nil {
				t.Fatalf("%T accepted data beyond the MOD pattern limit", reader)
			}
		}
	})

	for _, marker := range []string{"FLT8", "EXO8"} {
		t.Run(marker, func(t *testing.T) {
			const maxBlocks = 256
			const blocksPerPattern = 2
			raw := module(blocksPerPattern, maxBlocks, pcm)
			copy(raw[signature:], marker)
			source, err := modconv.ReadSource(bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}

			if len(source.Patterns) != maxBlocks/blocksPerPattern || !bytes.Equal(source.Samples[0], pcm) {
				t.Fatal("incorrect split-pattern count or sample boundary")
			}

			raw = module(blocksPerPattern, maxBlocks+blocksPerPattern, pcm)
			copy(raw[signature:], marker)
			if _, err := modconv.ReadSource(bytes.NewReader(raw)); err == nil {
				t.Fatal("accepted 129 split patterns")
			}
		})
	}

	t.Run("playbackMode", func(t *testing.T) {
		const lastPattern = 2
		raw := module(1, lastPattern+1, pcm)
		copy(raw[headerSize+lastPattern*patternSize:], []byte{0x00, 0x38, 0x10, 0x00})
		for _, active := range []bool{false, true} {
			if active {
				raw[songLength], raw[secondOrder] = 2, lastPattern
			}

			_, _, options, err := modconv.ReadWithOptions(bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}

			if options.Amiga != !active || options.ProTracker != !active {
				t.Errorf("out-of-range note active=%t: Amiga=%t ProTracker=%t",
					active,
					options.Amiga,
					options.ProTracker)
			}
		}
	})

	active := module(1, 1, pcm)
	active[songLength] = 2
	padded := module(127, 2, pcm)
	for _, test := range []struct {
		name string
		raw  []byte
	}{
		{"missingActivePattern", active},
		{"shortPattern", padded[:headerSize+patternSize-1]},
		{"shortSample", padded[:len(padded)-1]},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, hint := range []string{"", "mod"} {
				if _, _, err := LoadFromReader(hint, bytes.NewReader(test.raw)); !errors.Is(err, io.ErrUnexpectedEOF) {
					t.Errorf("hint %q: got %v, want unexpected EOF",
						hint,
						err)
				}
			}
		})
	}
}

func TestFormatProbeDamaged(t *testing.T) {
	for _, test := range []struct {
		format, signature string
		offset, size      int
	}{
		{"xm", "Extended Module: ", 0, 19},
		{"it", "IMPM", 0, 17},
		{"s3m", "SCRM", 44, 48},
		{"mod", "M.K.", 1080, 1084},
		{"mod", "32CH", 1080, 1084},
	} {
		t.Run(test.signature, func(t *testing.T) {
			raw := make([]byte, test.size)
			copy(raw[test.offset:], test.signature)
			_, _, want := LoadFromReader(test.format, bytes.NewReader(raw))
			if want == nil || errors.Is(want, errUnsupported) {
				t.Fatalf("no explicit decoder error: %v",
					want)
			}

			reader := bytes.NewReader(append([]byte("prefix"), raw...))
			for _, hint := range []string{"", test.format} {
				if _, err := reader.Seek(6, io.SeekStart); err != nil {
					t.Fatal(err)
				}

				if data, loader, err := LoadFromReader(hint, reader); data != nil || loader != nil || !errors.Is(err, want) || reader.Len() != len(raw) {
					t.Fatalf("hint %q: got %v and %d bytes left, want %v and %d",
						hint,
						err,
						reader.Len(),
						want,
						len(raw))
				}
			}

			path := filepath.Join(t.TempDir(), "misleading.xm")
			if err := os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}

			if _, _, err := Load(path); !errors.Is(err, want) {
				t.Fatalf("got %v for path, want %v",
					err,
					want)
			}
		})
	}
}

func TestFormatProbeSignatureIsNotFinal(t *testing.T) {
	raw := make([]byte, 1084+1024)
	copy(raw, "Extended Module: ")
	raw[950] = 1
	copy(raw[1080:], "M.K.")
	if _, _, err := LoadFromReader("xm", bytes.NewReader(raw)); err == nil {
		t.Fatal("expected misleading XM signature to fail decoding")
	}

	if _, loader, err := LoadFromReader("", bytes.NewReader(raw)); err != nil || loader != mod.MOD {
		t.Fatalf("expected valid MOD after failed XM: %T %v",
			loader,
			err)
	}

	for _, signature := range []string{"0CHN", "00CN", "1xCH", "EXO5", "TDZ0", "????"} {
		clear(raw)
		copy(raw[1080:], signature)
		reader := bytes.NewReader(raw)
		if _, _, err := LoadFromReader("", reader); !errors.Is(err, errUnsupported) || reader.Len() != len(raw) {
			t.Fatalf("unrecognized %q: %v and %d bytes left",
				signature,
				err,
				reader.Len())
		}
	}
}

func TestLoadFromReaderUnknownFormat(t *testing.T) {
	_, _, err := LoadFromReader("zzz", bytes.NewReader(nil))
	if err == nil || err.Error() != "unsupported format" {
		t.Fatalf("expected unsupported format error, got %v", err)
	}
}

func TestLoadFromReaderNoFormatFallsThrough(t *testing.T) {
	_, _, err := LoadFromReader("", bytes.NewReader([]byte("not a module")))
	if err == nil {
		t.Fatalf("expected error for unsupported data")
	}
	if err.Error() != "unsupported format" {
		t.Fatalf("expected unsupported format error, got %v", err)
	}
}

func TestLoadNonexistentFileReturnsNotExist(t *testing.T) {
	_, _, err := Load("this_file_should_not_exist_12345.s3m")
	if err == nil {
		t.Fatalf("expected error for missing file")
	}
	if !os.IsNotExist(err) {
		t.Fatalf("expected os.IsNotExist, got %v", err)
	}
}

func TestLoadUnsupportedFormatFromExistingFile(t *testing.T) {
	f, err := os.CreateTemp("", "unsupported*.bin")
	if err != nil {
		t.Fatalf("failed to create temp file: %v", err)
	}
	name := f.Name()
	_, _ = f.WriteString("not a module")
	_ = f.Close()
	t.Cleanup(func() { _ = os.Remove(name) })

	_, _, err = Load(name)
	if err == nil {
		t.Fatalf("expected unsupported format error")
	}
	if err.Error() != "unsupported format" {
		t.Fatalf("expected unsupported format, got %v", err)
	}
}
