package load

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
	"testing/iotest"

	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"
)

func amsString(raw []byte, name string) []byte {
	return append(append(raw, byte(len(name))), name...)
}

func amsBlock(raw, block []byte) []byte {
	return append(binary.LittleEndian.AppendUint32(raw, uint32(len(block))), block...)
}

func extremeFixture() []byte {
	raw := append([]byte("Extreme"), 1, 1, 0x81, 2, 1, 0, 1, 0, 0, 2, 0, 0xaa, 0xbb)
	raw = append(raw, 8, 0, 0, 0, 1, 0, 0, 0, 7, 0, 0, 0, 0x80, 0x40, 0x1f, 127, 1)
	raw = append(raw, 4, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 63, 0x80)
	for _, name := range []string{"Extreme test  ", "packed", "wide", "left", "right", "intro"} {
		raw = amsString(raw, name)
	}

	raw = append(raw, 2, 0, 'A', 0x82, 0, 0)
	pattern := []byte{
		0, 0xb0, 1, 0xe0, 0x0f, 1, 0xc1, 0x0f, 150,
		0xc0, 0x50,
		0xc0, 0x0f, 125,
		0xc0, 0x0c, 0,
		0x80, 1, 0,
	}
	raw = amsBlock(raw, append(pattern, bytes.Repeat([]byte{0xff}, 59)...))
	raw = append(raw, 8, 0, 0, 0, 5, 0, 0, 0, 0xee, 0x80, 0x40, 0xee, 6, 0)
	return append(raw, 0, 0x80, 0, 0xc0, 0, 0, 0, 0x40)
}

func amsTicks(t *testing.T, data song.Data, lengths ...int) []float64 {
	t.Helper()
	var user settings.UserSettings
	user.Reset()
	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	out := sampler.NewSampler(48000, 2, 1, nil)
	out.Stereo = &mixing.StereoMixer{}
	levels := make([]float64, len(lengths))
	for tick, want := range lengths {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		frames := out.Stereo.Frames
		if len(frames) != want {
			t.Fatalf("tick %d: got %d frames, want %d",
				tick,
				len(frames),
				want)
		}

		for _, frame := range frames[len(frames)/2:] {
			levels[tick] += float64(frame[0]+frame[1]) / float64(len(frames))
		}
	}

	return levels
}

func TestAMSExtreme(t *testing.T) {
	loaded, err := AMS(iotest.OneByteReader(bytes.NewReader(extremeFixture())), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song[period.Hertz])
	if data.Name != "Extreme test" || data.GetNumChannels() != 2 || data.InitialBPM != 125 || data.InitialTempo != 6 || len(data.Patterns[0]) != 64 || len(data.Instruments) != 2 {
		t.Fatal("wrong Extreme header or pattern size")
	}

	row := data.Patterns[0][0].(layout.Row[period.Hertz])
	if row[0].Note != 60 || row[0].VolPan != 32 || row[0].Effect.ToRune() != 'A' || row[1].Effect.ToRune() != 'T' || !data.Patterns[0][4].(layout.Row[period.Hertz])[0].Note.IsNoteOff() {
		t.Fatal("wrong Extreme note, independent volume, effect or key-off")
	}

	packed := data.Instruments[0]
	voice := packed.Inst.(*amsPCM)
	begin, end, looped := voice.PlaybackBounds()
	if !looped || begin != 1 || end != 7 || packed.SampleRate != 16000 || packed.Static.Name != "packed" || voice.Sample.Length() != 8 {
		t.Fatal("incorrect packed sample parameters")
	}

	if number, slot := data.Instruments[1].Static.ID.GetIndexAndSample(); number != 1 || slot != 1 {
		t.Fatal("wrong Extreme sample identity")
	}

	wide := data.Instruments[1].Inst.(*amsPCM)
	for _, want := range []float32{-1, -0.5, 0, 0.5} {
		frame, err := wide.Sample.Read()
		if err != nil || float32(frame.Get(0)) != want {
			t.Fatalf("wrong signed PCM: got %g, %v; want %g",
				frame.Get(0),
				err,
				want)
		}
	}

	levels := amsTicks(t, data, 800, 800, 960, 960)
	if levels[0] <= 0 || math.Abs(levels[1]/levels[0]-0.5) > 0.001 || math.Abs(levels[2]-levels[1]) > 1e-6 || levels[3] != 0 {
		t.Fatalf("independent volume and tempo playback: %v", levels)
	}
}

func TestAMSExtremeReject(t *testing.T) {
	raw := extremeFixture()
	for end := range len(raw) {
		if _, err := AMS(bytes.NewReader(raw[:end]), nil); err == nil {
			t.Fatalf("accepted Extreme truncation at %d", end)
		}
	}

	for _, offset := range []int{0, 8, 12, 14, 17, 23, len(raw) - 19, len(raw) - 15, len(raw) - 10} {
		malformed := bytes.Clone(raw)
		malformed[offset] = 0xff
		if _, err := AMS(bytes.NewReader(malformed), nil); err == nil {
			t.Fatalf("accepted corrupt Extreme field at %d", offset)
		}
	}
}
