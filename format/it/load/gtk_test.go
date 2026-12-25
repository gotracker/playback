package load

import (
	"bytes"
	"encoding/binary"
	"testing"
	"testing/iotest"

	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"
)

func gtkFixture(version byte) []byte {
	header := make([]byte, 206)
	copy(header, "GTK")
	header[3] = version
	copy(header[4:], "Loop jump  ")
	header[197], header[199], header[201], header[203] = 1, 2, 1, 1
	size, width := 48, 1
	if version >= 3 {
		size = 64
	}

	sample := make([]byte, size)
	copy(sample, "Pulse")
	if version >= 2 {
		width = 2
		sample[size-19] = byte(width)
		binary.BigEndian.PutUint16(sample[size-18:], 8363)
	}

	if version >= 3 {
		binary.BigEndian.PutUint16(sample[42:], 2048)
	}

	fields := sample[size-16:]
	binary.BigEndian.PutUint32(fields, uint32(512*width))
	binary.BigEndian.PutUint32(fields[4:], uint32(256*width))
	binary.BigEndian.PutUint32(fields[8:], uint32(256*width))
	binary.BigEndian.PutUint16(fields[12:], 256)
	pattern := []byte{48, 1, 0x90, 6, 0, 0, 0x0f, 3}
	if version == 4 {
		pattern = []byte{48, 1, 0x90, 6, 255, 0, 0, 0x0f, 3, 127}
	}

	lead := bytes.Repeat([]byte{0xc0, 0}[:width], 256)
	loop := bytes.Repeat([]byte{0x40, 0}[:width], 256)
	return bytes.Join([][]byte{header, sample, make([]byte, 512), pattern, lead, loop}, nil)
}

func graoumfRender(t *testing.T, data song.Data, ticks int) []mixing.StereoFrame {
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

func TestGTKVersionPlayback(t *testing.T) {
	for version := byte(1); version <= 4; version++ {
		data, err := GTK(bytes.NewReader(gtkFixture(version)), nil)
		if err != nil {
			t.Fatalf("GTK %d: %v",
				version,
				err)
		}

		loaded := data.(*layout.Song[period.Hertz])
		first := loaded.Patterns[0][0].(layout.Row[period.Hertz])[0]
		second := loaded.Patterns[0][1].(layout.Row[period.Hertz])[0]
		if loaded.Name != "Loop jump" || first.GetNote() != note.Normal(60) || first.Instrument != 1 || first.Effect.ToRune() != 'O' || first.EffectParameter != 1 || second.Effect.ToRune() != 'A' || second.EffectParameter != 3 {
			t.Fatalf("GTK %d: unexpected rows %v, %v",
				version,
				first,
				second)
		}

		if first.HasVolume() != (version == 4) || version == 4 && (first.VolPan != 64 || second.VolPan != 32) {
			t.Fatalf("GTK %d: incorrect fifth-byte volume", version)
		}

		audio := graoumfRender(t, data, 1)
		if len(audio) != 960 || audio[480][0]+audio[480][1] <= 0 {
			t.Fatalf("GTK %d did not play the positive loop", version)
		}
	}
}

func TestGTKFalconOffset(t *testing.T) {
	for _, test := range []struct {
		offset, frames, loopStart int
		wide, looping             bool
		want                      int
	}{
		{0, 512, 0, false, false, 1},
		{4, 512, 256, true, true, 2},
		{6, 512, 248, true, true, 1},
		{3, 512, 0, false, true, 0},
		{3, 512, 510, false, true, 1},
		{0x321, 512, 0, false, false, 0x321},
	} {
		got := graoumfOffset(test.offset, test.frames, test.loopStart, test.wide, test.looping)
		if got != test.want {
			t.Errorf("offset %+v: got %d",
				test,
				got)
		}
	}
}

func TestGTKEffects(t *testing.T) {
	for _, test := range []struct {
		version               int
		effect, param, volume byte
		command               rune
		argument, volPan      byte
	}{
		{-3, 0x01, 6, 0, 'F', 6, 0},
		{-3, 0x0b, 2, 0, 'B', 2, 0},
		{-3, 0x0d, 0x23, 0, 'C', 0x23, 0},
		{-3, 0x09, 17, 0, 'S', 0xdf, 0},
		{-3, 0x10, 0x37, 0, 'J', 0x37, 0},
		{-3, 0x11, 0xff, 0, 'F', 0xfe, 0},
		{-3, 0x18, 0x11, 0, 'L', 0xe0, 0},
		{-3, 0x20, 128, 0, 0, 0, 32},
		{-3, 0x37, 0, 0, 0, 0, 32},
		{-3, 0x48, 0, 0, 'X', 128, 0},
		{-3, 0x5f, 255, 0, 'V', 128, 0},
		{-3, 0x83, 129, 0, 'Q', 3, 33},
		{-4, 0x83, 129, 127, 'Q', 3, 32},
		{-4, 0xa5, 4, 0, 'D', 0xf4, 0},
		{-4, 0xb1, 2, 0, 0, 0, 0},
		{5, 0x83, 129, 0, 'Q', 129, 0x8d},
		{9, 0x83, 129, 0x30, 'Q', 129, 32},
		{9, 0x20, 64, 0x30, 0, 0, 16},
		{9, 0xb1, 2, 0, 'S', 0xb2, 0},
		{9, 0xc2, 12, 0, 'M', 48, 0},
	} {
		module := graoumfSong{version: test.version, channels: 1}
		pattern := module.pattern([]byte{48, 1, test.effect, test.param, test.volume}, 1, 1, 5, 1)
		cell := pattern[0].(layout.Row[period.Hertz])[0]
		if cell.What.HasCommand() != (test.command != 0) || test.command != 0 && cell.Effect.ToRune() != test.command || byte(cell.EffectParameter) != test.argument || cell.VolPan != test.volPan || cell.What.HasVolPan() != (test.volPan != 0) {
			t.Errorf("effect %+v: got %+v",
				test,
				cell)
		}
	}
}

func TestGTKTempoPlayback(t *testing.T) {
	data := gtkFixture(1)
	pattern := data[206+48+512:]
	pattern[2], pattern[3], pattern[6], pattern[7] = 0xa8, 1, 0x0f, 150
	loaded, err := GTK(bytes.NewReader(data), nil)
	if err != nil {
		t.Fatal(err)
	}

	if audio := graoumfRender(t, loaded, 2); len(audio) != 960+800 || audio[480][0]+audio[480][1] >= 0 {
		t.Fatalf("unexpected speed, BPM or sample start: %d frames", len(audio))
	}
}

func TestGTKExtendedOffsetPlayback(t *testing.T) {
	const (
		patternStart = 206 + 48 + 512
		position     = 0x101 * 256
	)
	data := gtkFixture(1)[:patternStart+8]
	fields := data[206+32:]
	binary.BigEndian.PutUint32(fields, position+512)
	clear(fields[4:12])
	copy(data[patternStart:], []byte{48, 1, 0xa8, 1, 0, 0, 0x91, 1})
	data = append(data, bytes.Repeat([]byte{0xc0}, position)...)
	data = append(data, bytes.Repeat([]byte{0x40}, 512)...)
	loaded, err := GTK(bytes.NewReader(data), nil)
	if err != nil {
		t.Fatal(err)
	}

	audio := graoumfRender(t, loaded, 2)
	if len(audio) != 1920 || audio[480][0] >= 0 || audio[1440][0] <= 0 {
		t.Fatal("12-bit offset without a note did not seek to the positive sample tail")
	}
}

func TestGTKOffsetMemoryPlayback(t *testing.T) {
	data := gtkFixture(2)
	pattern := data[206+48+512:]
	copy(pattern, []byte{48, 1, 0x90, 2, 48, 0, 0x90, 1})
	loaded, err := GTK(bytes.NewReader(data), nil)
	if err != nil {
		t.Fatal(err)
	}

	audio := graoumfRender(t, loaded, 7)
	if len(audio) != 7*960 || audio[480][0] <= 0 || audio[6*960+480][0] >= 0 {
		t.Fatal("16-bit offset rounded to zero incorrectly recalled the previous offset")
	}
}

func TestGTKRelativeTempoVolume(t *testing.T) {
	module := graoumfSong{version: -4, channels: 1, bpm: 125}
	pattern := module.pattern([]byte{0, 0, 0xa9, 128, 127}, 1, 1, 5, 0)
	cell := pattern[0].(*graoumfOffsetRow).PlaybackChannelWithState(0, 0, 0, 6, 150)
	if !cell.HasVolume() || cell.GetVolume() != 32 {
		t.Fatal("relative tempo dropped the GTK v4 volume column")
	}
}

func TestGTKInheritedOffsetAndTempo(t *testing.T) {
	const patternStart = gtkHeaderSize + 48 + gtkOrderBytes
	raw := gtkFixture(2)
	raw[203], raw[gtkHeaderSize+48+1] = 2, 1
	patterns := []byte{
		48, 0, 0x90, 1, 0, 0, 0xa9, 128,
		48, 1, 0xa8, 1, 0, 0, 0x0f, 150,
	}
	data := bytes.Join([][]byte{raw[:patternStart], patterns, raw[patternStart+8:]}, nil)
	loaded, err := GTK(bytes.NewReader(data), nil)
	if err != nil {
		t.Fatal(err)
	}

	audio := graoumfRender(t, loaded, 4)
	if len(audio) != 960+3*800 {
		t.Fatalf("relative tempo ignored the previous order: %d frames", len(audio))
	}

	if audio[960+800+400][0] >= 0 {
		t.Fatal("the inherited 16-bit sample did not start at frame zero")
	}
}

func TestGTKDetectionAndBounds(t *testing.T) {
	fixture := gtkFixture(4)
	if _, err := GTK(iotest.OneByteReader(bytes.NewReader(fixture)), nil); err != nil {
		t.Fatal(err)
	}

	if _, err := GTK(bytes.NewReader(gt2Fixture(5, false)), nil); err == nil {
		t.Fatal("GTK accepted GT2 data")
	}

	for _, size := range []int{0, 205, 206 + 63, 206 + 64 + 511, 206 + 64 + 512 + 9, len(fixture) - 1} {
		if _, err := GTK(bytes.NewReader(fixture[:size]), nil); err == nil {
			t.Errorf("GTK accepted %d-byte prefix", size)
		}
	}

	for _, test := range []struct {
		name   string
		offset int
		bytes  []byte
	}{
		{"signature", 2, []byte{'2'}},
		{"old", 3, []byte{0}},
		{"new", 3, []byte{5}},
		{"sample count", 196, []byte{1, 0}},
		{"rows", 198, []byte{0, 0}},
		{"channels", 201, []byte{33}},
		{"restart", 205, []byte{1}},
		{"sample width", 206 + 45, []byte{3}},
		{"sample length", 206 + 48, []byte{255, 255, 255, 254}},
		{"loop overflow", 206 + 56, []byte{255, 255, 255, 255}},
		{"pattern slot", 206 + 64, []byte{255, 255}},
	} {
		data := bytes.Clone(fixture)
		copy(data[test.offset:], test.bytes)
		if _, err := GTK(bytes.NewReader(data), nil); err == nil {
			t.Errorf("GTK accepted invalid %s", test.name)
		}
	}
}
