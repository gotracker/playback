package mod

import (
	"bytes"
	"io"
	"testing"

	_ "github.com/gotracker/playback/format/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
)

func TestLoadFromReaderRejectsInvalidData(t *testing.T) {
	_, err := MOD.LoadFromReader(bytes.NewReader([]byte("bad")), nil)
	if err == nil {
		t.Fatalf("expected error for invalid MOD data")
	}
}

const (
	modHeaderSize = 1084
	modBlockSize  = 1024
	modMarker     = 1080
)

func variantModule(marker string, blocks int) []byte {
	const sampleLength = 32
	raw := make([]byte, modHeaderSize+blocks*modBlockSize)
	raw[43], raw[45], raw[49], raw[950] = sampleLength/2, 64, sampleLength/2, 1
	copy(raw[modMarker:], marker)
	copy(raw[modHeaderSize:], []byte{1, 0xac, 0x10, 0})
	return append(raw, bytes.Repeat([]byte{0x40}, sampleLength)...)
}

func variantPlayer(t *testing.T, data *layout.Song) func() (machine.Position, []mixing.StereoFrame) {
	t.Helper()
	var user settings.UserSettings
	user.Reset()
	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	out := sampler.NewSampler(8000, 2, 1, nil)
	out.Stereo = &mixing.StereoMixer{}
	position := player.(interface{ GetPosition() machine.Position }).GetPosition
	return func() (machine.Position, []mixing.StereoFrame) {
		t.Helper()
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		return position(), out.Stereo.Frames
	}
}

func TestNoiseTrackerPlayback(t *testing.T) {
	const vblankFrames = 160
	for _, test := range []struct {
		marker                  string
		param, breakParam       byte
		speed, frames, breakRow int
	}{
		{"N.T.", 0x28, 0x12, 40, vblankFrames, 0},
		{"M&K!", 0x28, 0x12, 40, vblankFrames, 0},
		{"FEST", 0x28, 0x12, 40, vblankFrames, 0},
		{"M.K.", 0x03, 0, 3, vblankFrames, 0},
		{"M.K.", 0x03, 0x32, 3, vblankFrames, 32},
		{"M.K.", 0x28, 0x12, 6, 500, 12},
	} {
		raw := variantModule(test.marker, 2)
		raw[950], raw[953] = 2, 1
		copy(raw[modHeaderSize+4:], []byte{0, 0, 0x0f, test.param, 0, 0, 0x0d, test.breakParam})
		loaders := []format{MOD, NST}
		if test.breakRow != 0 {
			loaders = loaders[:1]
		}

		for _, loader := range loaders {
			loaded, err := loader.LoadFromReader(bytes.NewReader(raw), nil)
			if err != nil {
				t.Fatal(err)
			}

			data := loaded.(*layout.Song)
			row := data.Patterns[0][0].(layout.Row)
			if !data.Amiga || data.InitialBPM != 125 || data.InitialTempo != 6 || row[2].MODEffect != 0xd00|uint16(test.breakParam) {
				t.Fatalf("%s: incorrect defaults or original break command", test.marker)
			}

			next := variantPlayer(t, data)
			for tick := range test.speed + 1 {
				pos, frames := next()
				want := test.frames
				if tick == 0 {
					want = vblankFrames
				}

				order := tick / test.speed
				if int(pos.Order) != order || int(pos.Row) != order*test.breakRow || pos.Tick != tick%test.speed || len(frames) != want || frames[80][0] <= 0 {
					t.Fatalf("%s F%02X tick %d: position %+v, %d frames, expected %d with audible sample",
						test.marker,
						test.param,
						tick,
						pos,
						len(frames),
						want)
				}
			}
		}
	}
}

func TestNoiseTrackerUnusedPattern(t *testing.T) {
	raw := variantModule("M.K.", 2)
	copy(raw[modHeaderSize+modBlockSize:], []byte{1, 0x53, 0x10, 0})
	for _, loader := range []format{NST, MOD, WOW} {
		loaded, err := loader.LoadFromReader(bytes.NewReader(raw), nil)
		if err != nil {
			t.Fatal(err)
		}

		data := loaded.(*layout.Song)
		if loader == NST {
			if data.NumChannels != 4 || len(data.Patterns) != 2 || data.Patterns[1][0].(layout.Row)[0].MODPeriod != 339 {
				t.Fatal("explicit NoiseTracker import lost the unused four-channel pattern")
			}
		} else if data.NumChannels != 8 || len(data.Patterns) != 1 {
			t.Fatal("expected WOW detection outside the explicit NoiseTracker loader")
		}
	}
}

func TestNoiseTrackerInvalid(t *testing.T) {
	raw := variantModule("N.T.", 1)
	for _, loader := range []format{NST, MOD} {
		for offset, value := range map[int]byte{950: 0, 952: 1, 45: 65, modHeaderSize: 0x20, modMarker: '?'} {
			bad := bytes.Clone(raw)
			bad[offset] = value
			if _, err := loader.LoadFromReader(bytes.NewReader(bad), nil); err == nil {
				t.Errorf("%s accepted malformed NoiseTracker data at %d",
					loader.variant,
					offset)
			}
		}

		if _, err := loader.LoadFromReader(bytes.NewReader(raw[:len(raw)-1]), nil); err == nil {
			t.Error("accepted truncated NoiseTracker sample")
		}
	}
}

func TestWOWPlayback(t *testing.T) {
	const (
		rowSize     = 8 * 4
		lastChannel = rowSize - 4
		patternSize = 64 * rowSize
		breakRow    = 12
		speed       = 3
	)

	raw := variantModule("M.K.", 4)
	raw[950], raw[953] = 2, 1
	raw[73], raw[75], raw[79] = 1, 64, 1
	raw[103], raw[105], raw[109] = 16, 64, 16
	raw = append(raw, 0x11, 0x22)
	raw = append(raw, bytes.Repeat([]byte{0xc0}, 32)...)
	clear(raw[modHeaderSize : modHeaderSize+4])
	copy(raw[modHeaderSize+lastChannel-4:], []byte{0, 0, 0x0d, 0x12, 1, 0xac, 0x1f, speed})
	copy(raw[modHeaderSize+patternSize+breakRow*rowSize+lastChannel:], []byte{1, 0x53, 0x30, 0})
	for _, loader := range []format{MOD, WOW} {
		loaded, err := loader.LoadFromReader(io.LimitReader(bytes.NewReader(raw), int64(len(raw))), nil)
		if err != nil {
			t.Fatal(err)
		}

		data := loaded.(*layout.Song)
		if data.NumChannels != 8 || data.Amiga || len(data.Patterns) != 2 {
			t.Fatal("expected two interleaved eight-channel patterns")
		}

		first := data.Patterns[0][0].(layout.Row)
		second := data.Patterns[1][breakRow].(layout.Row)
		if len(first) != 8 || first[7].MODPeriod != 428 || len(second) != 8 || second[7].Instrument != 3 || second[7].MODPeriod != 339 {
			t.Fatal("channel eight lost or decoded at the wrong stride")
		}

		next := variantPlayer(t, data)
		for tick := range speed + 2 {
			pos, frames := next()
			order := tick / speed
			if int(pos.Order) != order || int(pos.Row) != order*breakRow || pos.Tick != tick%speed || len(frames) != 160 {
				t.Fatalf("tick %d: position %+v, %d frames",
					tick,
					pos,
					len(frames))
			}

			if level := frames[80][0]; order == 0 && level <= 0 || order == 1 && level >= 0 {
				t.Fatalf("tick %d: channel eight played the wrong sample: %g",
					tick,
					level)
			}
		}
	}
}

func TestWOWLookalikes(t *testing.T) {
	raw := variantModule("M.K.", 2)
	copy(raw[modHeaderSize+28:], []byte{1, 0xac, 0x10, 0})
	for _, test := range []struct {
		name   string
		offset int
		value  byte
	}{
		{"volume", 45, 63},
		{"finetune", 44, 1},
		{"empty slot finetune", 74, 1},
		{"restart", 951, 1},
		{"hidden order", 953, 1},
		{"two required patterns", 952, 1},
	} {
		bad := bytes.Clone(raw)
		bad[test.offset] = test.value
		if _, err := WOW.LoadFromReader(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("WOW accepted %s", test.name)
		}

		if data, err := MOD.LoadFromReader(bytes.NewReader(bad), nil); err != nil || data.GetNumChannels() != 4 {
			t.Errorf("%s: expected ordinary four-channel MOD, got error %v",
				test.name,
				err)
		}
	}

	empty := bytes.Clone(raw[:modHeaderSize+2*modBlockSize])
	empty[43] = 0
	trailing := append(variantModule("M.K.", 1), bytes.Repeat([]byte{0xff}, modBlockSize)...)
	for _, bad := range [][]byte{empty, trailing, raw[:len(raw)-1], append(bytes.Clone(raw), 1, 2), []byte("bad")} {
		if _, err := WOW.LoadFromReader(bytes.NewBuffer(bad), nil); err == nil {
			t.Fatalf("accepted invalid WOW of size %d", len(bad))
		}
	}

	control, err := MOD.LoadFromReader(bytes.NewReader(trailing), nil)
	if err != nil || control.GetNumChannels() != 4 {
		t.Fatalf("four-channel control with trailing data: %v", err)
	}

	_, frames := variantPlayer(t, control.(*layout.Song))()
	if frames[80][0] <= 0 {
		t.Fatal("played trailing data instead of four-channel sample")
	}
}

func TestExplicitMODVariants(t *testing.T) {
	for _, test := range []struct {
		marker   string
		blocks   int
		effect   byte
		channels int
		explicit format
	}{
		{"N.T.", 1, 0x0f, 4, NST},
		{"M&K!", 1, 0x0f, 4, NST},
		{"FEST", 1, 0x0f, 4, NST},
		{"M.K.", 1, 0x0d, 4, MOD},
		{"M.K.", 1, 0x0f, 4, MOD},
		{"M!K!", 1, 0x0d, 4, MOD},
		{"M.K.", 2, 0x0d, 8, WOW},
		{"8CHN", 2, 0x0d, 8, MOD},
	} {
		raw := variantModule(test.marker, test.blocks)
		copy(raw[modHeaderSize+28:], []byte{1, 0x53, 0x10 | test.effect, 0x32})
		for _, loader := range []format{MOD, NST, WOW} {
			data, err := loader.LoadFromReader(bytes.NewReader(raw), nil)
			if loader != MOD && loader != test.explicit {
				if err == nil {
					t.Errorf("%s accepted %s with %d channels and effect %x",
						loader.variant,
						test.marker,
						test.channels,
						test.effect)
				}

				continue
			}

			if err != nil || data.GetNumChannels() != test.channels {
				t.Fatalf("%s loading %s: expected %d channels, error %v",
					loader.variant,
					test.marker,
					test.channels,
					err)
			}
		}
	}
}
