package load

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"

	"github.com/gotracker/playback/format/it/layout"
	itPeriod "github.com/gotracker/playback/format/it/period"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/voice/loop"
	"github.com/gotracker/playback/voice/pcm"
)

func velvetFixture(revision byte) []byte {
	raw := amsString([]byte("AMShdr\x1a"), "Velvet")
	raw = append(raw, revision, 2, 3, 1, 0, 1, 0)
	if revision == 2 {
		raw = append(raw, 0x80, 125, 3, 4, 5, 6, 0x40, 0)
	} else {
		raw = append(raw, 125, 3, 0)
	}

	keys := make([]byte, 120)
	keys[12], keys[60], keys[107] = 1, 1, 1
	if revision == 0 {
		keys = keys[12:108]
	}

	raw = amsString(raw, "lead")
	raw = append(raw, 2)
	raw = append(raw, keys...)
	raw = append(raw,
		1, 1, 0, 2, 3, 0, 0, 127, 1, 0, 63, 2, 0, 0,
		1, 0, 0, 1, 2, 0, 0, 128, 1, 1, 255,
		1, 0, 0, 1, 2, 0, 0, 128, 2, 0, 192,
		0, 0, 0x31, 0x6e, 5)
	raw = amsString(raw, "positive")
	raw = append(raw, 8, 0, 0, 0, 0, 0, 0, 0, 8, 0, 0, 0, 1, 2, 0x80, 0x40, 0x1f, 0, 127, 8)
	raw = amsString(raw, "negative")
	raw = append(raw, 4, 0, 0, 0, 0, 0, 0, 0, 4, 0, 0, 0, 1, 2, 0x80, 0x40, 0x1f, 0xf4, 127, 0x1d)
	raw = amsString(raw, "empty")
	raw = append(raw, 0)
	raw = amsString(raw, "shadow")
	raw = append(raw, 1)
	raw = append(raw, make([]byte, len(keys)+15)...)
	raw = append(raw, 1, 0, 0, 0, 0)
	raw = amsString(raw, "copy")
	raw = append(raw, 8, 0, 0, 0, 0, 0, 0, 0, 8, 0, 0, 0, 1, 2, 0x40, 0x40, 0x1f, 12, 63, 8)
	raw = amsString(raw, "composer")
	raw = amsString(raw, "first")
	raw = append(raw, make([]byte, 31)...)
	raw = append(raw, 14, 0, 0, 0, 8, 0, 0, 0, 1, 0, 1, 0xff, 'a', 8, 0, 0)
	pattern := amsString([]byte{3, 31}, "intro")
	pattern = append(pattern, 0x80, 62, 1, 0x80, 50, 1, 0x80, 1, 0, 0xff)
	raw = amsBlock(raw, pattern)
	raw = append(raw, bytes.Repeat([]byte{64}, 8)...)
	return append(raw, 8, 0, 0, 0, 5, 0, 0, 0, 0xff, 0x2a, 0xbf, 0xff, 6, 0)
}

func TestAMS2Velvet(t *testing.T) {
	for revision := range byte(3) {
		loaded, err := AMS2(bytes.NewReader(velvetFixture(revision)), nil)
		if err != nil {
			t.Fatalf("2.0%d: %v",
				revision,
				err)
		}

		data := loaded.(*layout.Song[period.Hertz])
		if data.Name != "Velvet" || data.GetNumChannels() != 32 || data.InitialBPM != 125 || data.InitialTempo != 3 || len(data.Patterns[0]) != 4 {
			t.Fatalf("wrong Velvet 2.0%d header", revision)
		}

		_, linear := data.MS.PeriodConverter.(itPeriod.LinearHertzConverter)
		if linear != (revision == 2) || data.Timing.Fraction != []int{0, 0, 5000}[revision] {
			t.Fatalf("wrong Velvet 2.0%d pitch mode or fractional BPM", revision)
		}

		if first := data.Patterns[0][0].(layout.Row[period.Hertz])[0]; first.Note != 60 || first.Instrument != 1 || !data.Patterns[0][2].(layout.Row[period.Hertz])[0].Note.IsNoteOff() {
			t.Fatal("wrong Velvet note translation")
		}

		for key, slot := range map[byte]int{0: 0, 12: 1, 48: 0, 60: 1, 107: 1, 119: 0} {
			index, pitch := data.InstrumentNoteMap[1][key].Split()
			if index != slot || byte(pitch) != key {
				t.Fatalf("2.0%d key %d: sample %d pitch %d",
					revision,
					key,
					index,
					pitch)
			}
		}

		if empty, _ := data.GetInstrument(2, 60); empty != nil {
			t.Fatal("empty instrument picked up another instrument's sample")
		}

		shadow, _ := data.GetInstrument(3, 60)
		if shadow == nil || shadow.GetSampleRate() != 32000 {
			t.Fatal("lost shadow sample tuning")
		}

		if number, slot := data.Instruments[2].Static.ID.GetIndexAndSample(); number != 2 || slot != 0 {
			t.Fatal("wrong Velvet instrument-local sample identity")
		}

		frame, err := shadow.GetData().(*amsPCM).Sample.Read()
		if err != nil || frame.Get(0) != 0.5 {
			t.Fatal("wrong shadow PCM")
		}

		mapped, key := data.GetInstrument(1, 60)
		if mapped == nil || key != 60 || mapped.GetSampleRate() != 8000 {
			t.Fatal("missing packed sample or wrong relative tone")
		}

		voice := mapped.GetData().(*amsPCM)
		if _, ok := voice.Loop.(*loop.PingPong); !ok || voice.Sample.Length() != 4 {
			t.Fatal("wrong Velvet 16-bit sample length or loop")
		}

		for range 4 {
			frame, err := voice.Sample.Read()
			if err != nil || frame.Get(0) != -0.5 {
				t.Fatal("wrong packed 16-bit PCM")
			}
		}

		if env := voice.VolEnv; !env.Enabled || len(env.Values) != 3 || env.Values[1].Y != 32 || env.Length != 3 || !env.Sustain.Enabled() || env.Loop.Enabled() || voice.FadeOut.Amount != 1.0/128 {
			t.Fatalf("volume envelope: %+v", env)
		}

		if env := voice.PanEnv; !env.Enabled || env.Length != 257 || env.Values[0].Y != 128 || env.Values[1].Y != 256 || !env.Sustain.Enabled() || env.Loop.Enabled() {
			t.Fatalf("pan envelope: %+v", env)
		}

		if env := voice.PitchFiltEnv; !env.Enabled || env.Values[1].Y != 2 || !env.Loop.Enabled() || env.Sustain.Enabled() {
			t.Fatalf("pitch envelope: %+v", env)
		}
	}
}

func TestAMS2Audio(t *testing.T) {
	for _, options := range [][]feature.Feature{nil, {feature.PreConvertSamples{Enabled: true, DesiredFormat: pcm.SampleDataFormatNative}}} {
		data, err := AMS2(bytes.NewReader(velvetFixture(2)), options)
		if err != nil {
			t.Fatal(err)
		}

		levels := amsTicks(t, data, 956, 956, 956, 956, 956, 956)
		if levels[0] >= 0 || levels[3] <= 0 {
			t.Fatalf("Velvet keyboard polarity: %v", levels)
		}

		for _, start := range []int{0, 3} {
			ramp := levels[start+1] / levels[start]
			hold := levels[start+2] / levels[start]
			if ramp <= hold || ramp >= 1 || math.Abs(hold-0.5) > 0.001 {
				t.Fatalf("Velvet volume ramp and sustain: %v", levels)
			}
		}
	}
}

func TestAMS2Reject(t *testing.T) {
	raw := velvetFixture(2)
	for end := range len(raw) {
		if _, err := AMS2(bytes.NewReader(raw[:end]), nil); err == nil {
			t.Fatalf("accepted Velvet truncation at %d", end)
		}
	}

	keys := bytes.Index(raw, []byte("lead")) + 5
	shadow := bytes.Index(raw, []byte("shadow")) + 7 + 120 + 15
	for _, offset := range []int{6, 14, 15, keys + 60, keys + 124, shadow, len(raw) - 2} {
		malformed := bytes.Clone(raw)
		malformed[offset] = 0xff
		if _, err := AMS2(bytes.NewReader(malformed), nil); err == nil {
			t.Fatalf("accepted corrupt Velvet field at %d", offset)
		}
	}

	malformed := bytes.Clone(raw)
	malformed[shadow] = 3
	if _, err := AMS2(bytes.NewReader(malformed), nil); err == nil {
		t.Fatal("accepted shadow cycle")
	}

	pattern := bytes.Index(raw, []byte("intro")) - 7
	binary.LittleEndian.PutUint32(malformed[pattern:], 0xffffffff)
	malformed[shadow] = 1
	if _, err := AMS2(bytes.NewReader(malformed), nil); err == nil {
		t.Fatal("accepted oversized pattern")
	}
}

func TestAMSDialects(t *testing.T) {
	if _, err := AMS(bytes.NewReader(velvetFixture(2)), nil); err == nil {
		t.Fatal("Extreme loader accepted Velvet Studio")
	}

	if _, err := AMS2(bytes.NewReader(extremeFixture()), nil); err == nil {
		t.Fatal("Velvet Studio loader accepted Extreme")
	}
}
