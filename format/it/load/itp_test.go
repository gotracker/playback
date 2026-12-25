package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"strings"
	"testing"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
)

type itpTestStream struct {
	*strings.Reader
	closed bool
}

func (stream *itpTestStream) Close() error {
	stream.closed = true
	return nil
}

func TestITPResourceOptIn(t *testing.T) {
	const name = `..\Strings\Viola.iti`
	if _, err := feature.Resources(nil).Read(name, 8); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("no resolver: %v", err)
	}

	stream := &itpTestStream{Reader: strings.NewReader("1234567890")}
	resolver := feature.ResourceResolver{Open: func(request string) (io.ReadCloser, error) {
		if request != name {
			t.Fatalf("unexpected resource name %q", request)
		}

		return stream, nil
	}}

	if _, err := feature.Resources([]feature.Feature{resolver}).Read(name, 8); err == nil || !stream.closed || stream.Len() != 1 {
		t.Fatalf("resource bound: err=%v, closed=%t, unread=%d",
			err,
			stream.closed,
			stream.Len())
	}
}

func itpTestInstrument(t *testing.T) []byte {
	t.Helper()
	var inst itfile.IMPIInstrument
	copy(inst.IMPI[:], "IMPI")
	inst.SampleCount, inst.TrackerVersion = 1, 0x214
	inst.GlobalVolume, inst.DefaultPan = 128, 0x80
	inst.NoteSampleKeyboard[48] = itfile.NoteSample{Note: 60, Sample: 1}
	var output bytes.Buffer
	if err := binary.Write(&output, binary.LittleEndian, inst); err != nil {
		t.Fatal(err)
	}

	header := itfile.Sample{GlobalVolume: 64, Volume: 64, Flags: 0x11, ConvertFlags: 1, Length: 8, LoopEnd: 8, C5Speed: 8000, SamplePointer: 554 + 80}
	copy(header.IMPS[:], "IMPS")
	if err := binary.Write(&output, binary.LittleEndian, header); err != nil {
		t.Fatal(err)
	}

	output.Write([]byte{64, 64, 64, 64, 192, 192, 192, 192})
	return output.Bytes()
}

func TestITPInstrument(t *testing.T) {
	raw := itpTestInstrument(t)
	file := itfile.File{Instruments: make([]itfile.IMPIIntf, 2)}
	remaining := uint64(16)
	for slot := range file.Instruments {
		if err := addITPInstrument(&file, slot, raw, &remaining); err != nil {
			t.Fatal(err)
		}

		mapping := file.Instruments[slot].(*itfile.IMPIInstrument).NoteSampleKeyboard[48]
		if int(mapping.Sample) != slot+1 || mapping.Note != 60 || len(file.Samples[slot].Data) != 8 {
			t.Fatalf("slot %d: %+v", slot, mapping)
		}
	}

	if err := addITPInstrument(&file, 0, raw, &remaining); err == nil {
		t.Fatal("ignored aggregate sample budget")
	}

	remaining = mptSampleLimit
	for _, end := range []int{3, 553, 633, len(raw) - 1} {
		if err := addITPInstrument(&file, 0, raw[:end], &remaining); err == nil {
			t.Fatalf("accepted truncation at %d", end)
		}
	}

	for _, field := range []int{554 + 48, 554 + 72} {
		bad := bytes.Clone(raw)
		binary.LittleEndian.PutUint32(bad[field:], ^uint32(0))
		if err := addITPInstrument(&file, 0, bad, &remaining); err == nil {
			t.Fatalf("accepted invalid sample field at %d", field)
		}
	}
}

func itpFixture(version uint32, path string) []byte {
	var raw []byte
	write := func(values ...uint32) {
		for _, value := range values {
			raw = binary.LittleEndian.AppendUint32(raw, value)
		}
	}

	raw = append(raw, "pti."...)
	write(version, 5)
	raw = append(raw, "Test\x00"...)
	write(0, 0x2001c, 256, 64, 3, 125, 2, 2)
	write(128, 0, 64)
	raw = append(raw, 'A', 0)
	write(64, 0x900, 32)
	raw = append(raw, 'B', 0)
	write(0, 0)
	if path == "" {
		write(0)
	} else if version == 0x103 {
		write(2)
		write(0, uint32(len(path)))
		raw = append(raw, path...)
	} else {
		write(2, 64)
		fields := make([]byte, 128)
		copy(fields[64:], path)
		raw = append(raw, fields...)
	}

	write(2)
	raw = append(raw, 0, 0xff)
	write(1, 1, 4)
	raw = append(raw, "Main"...)
	write(6, 4)
	raw = append(raw, 49, 2, 1, 16, 64, 2)
	raw = append(raw, make([]byte, 6)...)
	raw = append(raw, 254, 0, 0, 17, 0, 150)
	raw = append(raw, make([]byte, 30)...)
	write(255, 0)
	return raw
}

func TestITPProject(t *testing.T) {
	const path = `Instruments\Strings.iti`
	instrument := itpTestInstrument(t)
	for version := uint32(0x100); version <= 0x103; version++ {
		raw := itpFixture(version, path)
		calls := 0
		resolver := feature.ResourceResolver{Open: func(name string) (io.ReadCloser, error) {
			calls++
			if name != path {
				t.Fatalf("unexpected resource %q", name)
			}

			return io.NopCloser(bytes.NewReader(instrument)), nil
		}}

		loaded, err := ITP(bytes.NewReader(raw), []feature.Feature{resolver})
		if err != nil {
			t.Fatal(err)
		}

		data := loaded.(*layout.Song[period.Hertz])
		if calls != 1 || data.Name != "Test" || len(data.ChannelSettings) != 2 || !data.ChannelSettings[1].Muted || !data.ChannelSettings[1].Surround || data.InitialBPM != 125 || data.InitialTempo != 3 {
			t.Fatalf("incorrect ITP header for version %#x", version)
		}

		inst, pitch := data.GetInstrument(2, 48)
		if inst == nil || pitch != 60 {
			t.Fatalf("incorrect keyboard mapping for version %#x", version)
		}

		var user settings.UserSettings
		user.Reset()
		player, err := machine.NewMachine(data, user)
		if err != nil {
			t.Fatal(err)
		}

		out := sampler.NewSampler(48000, 2, 1, nil)
		out.Stereo = &mixing.StereoMixer{}
		for tick, expected := range []int{960, 960, 800, 800} {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			frames := out.Stereo.Frames
			if len(frames) != expected {
				t.Fatalf("tick %d: got %d frames, want %d", tick, len(frames), expected)
			}

			crossings := 0
			for pos := 1; pos < len(frames); pos++ {
				if frames[pos-1][0] > 0 && frames[pos][0] <= 0 {
					crossings++
				}
			}

			if tick < 2 && crossings != 20 || tick == 3 && crossings != 0 {
				t.Fatalf("tick %d: got %d downward crossings", tick, crossings)
			}
		}
	}
}

func TestITPMissingResource(t *testing.T) {
	const path = "absent.iti"
	raw := itpFixture(0x103, path)
	calls := 0
	resolver := feature.ResourceResolver{Open: func(string) (io.ReadCloser, error) {
		calls++
		return nil, fs.ErrNotExist
	}}
	for _, options := range [][]feature.Feature{nil, {resolver}} {
		if _, err := ITP(bytes.NewReader(raw), options); !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), path) {
			t.Fatalf("missing resource: %v", err)
		}
	}

	for end := range len(raw) {
		if _, err := ITP(bytes.NewReader(raw[:end]), []feature.Feature{resolver}); err == nil {
			t.Fatalf("accepted truncated project at %d", end)
		}
	}

	if calls != 1 {
		t.Fatalf("made %d resource requests, want 1", calls)
	}
}

func TestITPStandaloneAndEmbeddedSample(t *testing.T) {
	sample := itpTestInstrument(t)[554:]
	binary.LittleEndian.PutUint32(sample[72:], 80)
	resolver := feature.ResourceResolver{Open: func(name string) (io.ReadCloser, error) {
		if name != "tone.its" {
			t.Fatalf("unexpected sample %q", name)
		}

		return io.NopCloser(bytes.NewReader(sample)), nil
	}}

	standalone := itpFixture(0x103, "tone.its")
	embedded := itpFixture(0x103, "")
	embedded = embedded[:len(embedded)-8]
	for _, field := range []uint32{2, 1, 2} {
		embedded = binary.LittleEndian.AppendUint32(embedded, field)
	}

	embedded = append(embedded, sample[:80]...)
	embedded = binary.LittleEndian.AppendUint32(embedded, 8)
	embedded = append(embedded, sample[80:]...)
	compressed := bytes.Clone(embedded[:len(embedded)-12])
	compressed[len(compressed)-80+18] |= byte(itfile.SampleFlagCompressed)
	block := []byte{9, 0, 64, 0, 0, 0, 0, 8, 0, 0, 0}
	compressed = binary.LittleEndian.AppendUint32(compressed, uint32(len(block)))
	compressed = append(compressed, block...)
	if _, err := ITP(bytes.NewReader(compressed[:len(compressed)-1]), nil); err == nil {
		t.Fatal("accepted truncated embedded sample")
	}

	for _, test := range []struct {
		project []byte
		options []feature.Feature
	}{{standalone, []feature.Feature{resolver}}, {embedded, nil}, {compressed, nil}} {
		loaded, err := ITP(bytes.NewReader(test.project), test.options)
		if err != nil {
			t.Fatal(err)
		}

		inst, pitch := loaded.GetInstrument(2, 48)
		if inst == nil || pitch != 48 {
			t.Fatal("sample did not retain its original pitch")
		}

		var user settings.UserSettings
		user.Reset()
		player, err := machine.NewMachine(loaded, user)
		if err != nil {
			t.Fatal(err)
		}

		out := sampler.NewSampler(48000, 2, 1, nil)
		out.Stereo = &mixing.StereoMixer{}
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		crossings := 0
		for pos := 1; pos < len(out.Stereo.Frames); pos++ {
			if out.Stereo.Frames[pos-1][0] > 0 && out.Stereo.Frames[pos][0] <= 0 {
				crossings++
			}
		}

		if crossings != 10 {
			t.Fatalf("unmapped sample produced %d cycles, want 10", crossings)
		}
	}
}

func itpTestWave() []byte {
	raw := []byte("RIFF\x00\x00\x00\x00WAVEfmt \x10\x00\x00\x00")
	raw = append(raw, 1, 0, 2, 0, 0x40, 0x1f, 0, 0, 0, 0x7d, 0, 0, 4, 0, 16, 0)
	raw = append(raw, "data\x08\x00\x00\x00"...)
	raw = append(raw, 1, 2, 3, 4, 5, 6, 7, 8)
	binary.LittleEndian.PutUint32(raw[4:], uint32(len(raw)-8))
	return raw
}

func TestITPWave(t *testing.T) {
	raw := itpTestWave()
	file := itfile.File{Samples: make([]itfile.FullSample, 2), Instruments: make([]itfile.IMPIIntf, 1)}
	copy(file.Samples[0].Header.IMPS[:], "IMPS")
	remaining := uint64(8)
	if err := addITPInstrument(&file, 0, raw, &remaining); err != nil {
		t.Fatal(err)
	}

	inst := file.Instruments[0].(*itfile.IMPIInstrument)
	sample := file.Samples[1]
	if inst.NoteSampleKeyboard[60].Sample != 2 || sample.Header.C5Speed != 8000 || sample.Header.Length != 2 || !sample.Header.Flags.IsStereo() || !sample.Header.Flags.Is16Bit() || !bytes.Equal(sample.Data, []byte{1, 2, 5, 6, 3, 4, 7, 8}) {
		t.Fatal("incorrect WAVE rate, sample mapping or stereo planes")
	}

	for _, field := range []int{4, 16, 22, 32, 34, 40} {
		bad := bytes.Clone(raw)
		bad[field] = 0xff
		remaining = 8
		if err := addITPInstrument(&file, 0, bad, &remaining); err == nil {
			t.Fatalf("accepted malformed WAVE field at %d", field)
		}
	}
}

func TestITPWaveLoops(t *testing.T) {
	project := itpFixture(0x103, "loop.wav")
	lastFrame := func(raw []byte) mixing.StereoFrame {
		t.Helper()
		resolver := feature.ResourceResolver{Open: func(string) (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(raw)), nil
		}}
		data, err := ITP(bytes.NewReader(project), []feature.Feature{resolver})
		if err != nil {
			t.Fatal(err)
		}

		frames := renderMDLDBM(t, data, 1)
		if len(frames) != 960 {
			t.Fatalf("got %d frames, want 960", len(frames))
		}

		return frames[len(frames)-1]
	}
	unlooped := lastFrame(itpTestWave())
	for _, test := range []struct {
		mode, start, end uint32
		valid            bool
	}{
		{0, 0, 0, true},
		{1, 1, 1, true},
		{0, 0, 1, true},
		{0, 1, 0, false},
		{0, 2, 2, false},
		{2, 0, 1, false},
	} {
		raw := append(itpTestWave(), "smpl\x3c\x00\x00\x00"...)
		var chunk [60]byte
		binary.LittleEndian.PutUint32(chunk[28:], 1)
		binary.LittleEndian.PutUint32(chunk[40:], test.mode)
		binary.LittleEndian.PutUint32(chunk[44:], test.start)
		binary.LittleEndian.PutUint32(chunk[48:], test.end)
		raw = append(raw, chunk[:]...)
		binary.LittleEndian.PutUint32(raw[4:], uint32(len(raw)-8))

		remaining := uint64(8)
		sample, err := itpWave(raw, &remaining)
		if err != nil {
			t.Fatal(err)
		}

		header := sample.Header
		boundsOK := header.LoopBegin == test.start && header.LoopEnd == test.end+1
		if header.Flags.IsLoopEnabled() != test.valid || header.Flags.IsLoopPingPong() != (test.valid && test.mode == 1) || test.valid && !boundsOK {
			t.Errorf("WAVE loop %+v: flags=%x, bounds=[%d,%d)",
				test,
				header.Flags,
				header.LoopBegin,
				header.LoopEnd)
		}

		last := lastFrame(raw)
		if (last != unlooped) != test.valid || test.valid && last == (mixing.StereoFrame{}) {
			t.Errorf("WAVE loop %+v: last frame %g, unlooped %g",
				test,
				last,
				unlooped)
		}
	}
}

func TestITPCell(t *testing.T) {
	for _, test := range []struct {
		command, param, effect, value byte
	}{
		{19, 0x62, 'S', 0xb2}, {19, 0x1a, 'F', 0xfa}, {19, 0xa3, 'D', 0x3f},
		{19, 0xd2, 'S', 0xd2}, {20, 0x91, 'S', 0x91}, {28, 0x22, 'E', 0xe2},
		{14, 0x31, 'C', 0x31}, {10, 0xff, 'O', 0xff}, {23, 0x80, 'V', 0x80},
	} {
		cell := itpCell([]byte{1, 5, 2, test.command, 32, test.param})
		if !cell.HasNote() || cell.Note != 0 || cell.Instrument != 5 || cell.VolPan != 160 || byte(cell.Effect)+'@' != test.effect || byte(cell.EffectParameter) != test.value {
			t.Fatalf("command %d/%02x: %v", test.command, test.param, cell)
		}
	}
}
