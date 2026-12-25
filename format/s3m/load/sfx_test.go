package load

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/voice/loop"
)

func sfxFixture(slots int) []byte {
	magic, extra := "SONG", 0
	if slots == 31 {
		magic, extra = "SO31", 4
	}

	start := slots*4 + 20
	orders := start + slots*30
	raw := make([]byte, orders+130+extra)
	binary.BigEndian.PutUint32(raw, 10)
	binary.BigEndian.PutUint32(raw[4:], 16)
	copy(raw[slots*4:], magic)
	binary.BigEndian.PutUint16(raw[slots*4+4:], 14565)
	copy(raw[start:], "short")
	raw[start+23], raw[start+24], raw[start+25] = 4, 1, 64
	start += 30
	copy(raw[start:], "pulse")
	raw[start+23], raw[start+25], raw[start+27], raw[start+29] = 2, 48, 1, 7
	copy(raw[orders:], []byte{2, 1, 0, 1})
	copy(raw[orders+130:], []byte{0xff, 0xfc, 0x0f, 0xff})
	patterns := make([]byte, 2*1024)
	copy(patterns, []byte{1, 0xac, 0x28, 0x2f, 1, 0xac, 0x27, 0x24})
	copy(patterns[3*16:], []byte{0xff, 0xfc, 0, 0})
	copy(patterns[1024:], []byte{1, 0x53, 0x20, 0, 0xff, 0xfe, 0, 0})
	raw = append(raw, patterns...)
	raw = append(raw, 0, 0, 0, 0, 0, 0, 0, 0, 255, 255)
	return append(raw, 0, 32, 64, 96, 127, 96, 64, 32, 0, 224, 192, 160, 128, 160, 192, 224)
}

func TestSoundFXHeaders(t *testing.T) {
	var control []mixing.StereoFrame
	for _, slots := range []int{15, 31} {
		reader := bytes.NewReader(append(sfxFixture(slots), 0xff))
		loaded, err := SoundFX(reader, nil)
		if err != nil {
			t.Fatal(err)
		}

		data := loaded.(*layout.Song)
		if reader.Len() != 1 || len(data.Instruments) != slots || !data.Amiga || data.NumChannels != 4 || data.InitialTempo != 6 || data.InitialBPM != 122 || data.RestartOrder != 1 || !slices.Equal(data.OrderList, []index.Pattern{0, 1}) {
			t.Fatalf("incorrect %d-sample header or stream length", slots)
		}

		short := data.Instruments[0].Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
		pulse := data.Instruments[1].Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
		repeat, ok := pulse.SustainLoop.(*loop.Normal)
		if !ok || repeat.Begin != 1 || repeat.End != 15 || pulse.Sample.Length() != 16 || short.Sample.Length() != 8 || data.Instruments[0].SampleRate != 8413 || data.Instruments[1].Static.Name != "pulse" {
			t.Fatalf("incorrect sample lengths, loop or finetune for %d slots", slots)
		}

		frames := dsmRender(t, data, 30)
		if control != nil && !slices.Equal(control, frames) {
			t.Fatal("v2 playback differs from v1")
		}

		control = frames
	}
}

func TestSoundFXSlidesAndBreak(t *testing.T) {
	loaded, err := SoundFX(bytes.NewReader(sfxFixture(31)), nil)
	if err != nil {
		t.Fatal(err)
	}

	amfPlayRow(t, loaded, 6)
	var user settings.UserSettings
	user.Reset()
	player, err := machine.NewMachine(loaded, user)
	if err != nil {
		t.Fatal(err)
	}

	state := player.(interface {
		GetChannelPeriod(index.Channel) (period.Amiga, error)
		GetPosition() machine.Position
	})
	periods := map[int][2]period.Amiga{
		0:  {428, 428},
		1:  {419, 432},
		5:  {383, 448},
		6:  {383, 448},
		7:  {381, 452},
		11: {381, 468},
		15: {381, 480},
		23: {381, 480},
	}
	for tick := range 25 {
		if err := player.Advance(); err != nil {
			t.Fatal(err)
		}

		if got := state.GetPosition(); int(got.Order) != tick/24 || int(got.Row) != tick%24/6 || got.Tick != tick%6 {
			t.Fatalf("unexpected break timing at tick %d: %+v",
				tick,
				got)
		}

		if want, ok := periods[tick]; ok {
			for lane, pitch := range want {
				if got, err := state.GetChannelPeriod(index.Channel(lane)); err != nil || got != pitch*4 {
					t.Fatalf("tick %d channel %d: period %d, want %d (err %v)",
						tick,
						lane,
						got,
						pitch*4,
						err)
				}
			}
		}
	}

	if got, err := state.GetChannelPeriod(0); err != nil || got != 339*4 {
		t.Fatalf("wrong note after pattern break: %d (%v)",
			got,
			err)
	}
}

func TestSoundFXSlideOrderVisits(t *testing.T) {
	const (
		orderOffset   = 530
		patternOffset = orderOffset + 130
		patternSize   = sfxRows * sfxChannels * 4
	)

	raw := sfxFixture(sfxV1Slots)
	copy(raw[orderOffset:], []byte{3, 1, 2, 0, 0})
	raw = slices.Insert(raw, patternOffset, make([]byte, patternSize)...)
	patterns := raw[patternOffset : patternOffset+3*patternSize]
	clear(patterns)
	copy(patterns, []byte{0, 0, 8, 0x2f, 0, 0, 7, 0x24})
	copy(patterns[patternSize+4:], []byte{1, 0xac, 0x20, 0})
	copy(patterns[2*patternSize:], []byte{1, 0xac, 0x20, 0, 0, 0, 0, 0, 0xff, 0xfc})
	copy(patterns[2*patternSize+16:], []byte{1, 0x53, 0x20, 0})
	loaded, err := SoundFX(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	for visit, target := range []uint16{381, 339} {
		pattern := data.Patterns[data.OrderList[visit+1]]
		first := pattern[0].(layout.Row)
		second := pattern[1].(layout.Row)
		if first[0].MODEffect == 0 || second[0].MODPeriod != target || first[1].MODEffect != 0 || second[1].HasNote() {
			t.Fatalf("visit %d: expected slide to %d on the first channel only, got %+v then %+v",
				visit,
				target,
				first,
				second)
		}
	}
}

func TestSoundFXLastSampleAndEvents(t *testing.T) {
	const (
		orderOffset   = 1074
		patternOffset = 1208
	)

	raw := sfxFixture(31)
	copy(raw[120:124], raw[4:8])
	clear(raw[4:8])
	copy(raw[orderOffset-30:], raw[174:204])
	clear(raw[174:204])
	raw[orderOffset+1] = 0xff
	pattern := raw[patternOffset:]
	copy(pattern, []byte{0x11, 0xac, 0xf8, 0x2f, 0x11, 0xac, 0xf2, 0x23, 0, 0, 2, 4, 0, 0, 1, 0x37})
	copy(pattern[16:], []byte{0x10, 0, 0xf5, 32, 0x10, 0, 0xf6, 50, 0, 0, 3, 0, 0, 0, 4, 0})
	copy(pattern[32:], []byte{0xff, 0xfd, 0xff, 0xff, 0xff, 0xfe, 0xff, 0xff})
	loaded, err := SoundFX(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	first := data.Patterns[0][0].(layout.Row)
	second := data.Patterns[0][1].(layout.Row)
	third := data.Patterns[0][2].(layout.Row)
	if data.RestartOrder != 0 || first[0].Instrument != 31 || first[1].MODEffect != 0x202 || first[2].MODEffect != 0x104 || first[3].MODEffect != 0x037 {
		t.Fatal("wrong restart, high instrument bit, portamento or arpeggio")
	}

	if second[0].Volume != 63 || !second[0].What.HasVolume() || second[0].MODEffect != 0x30f || second[1].Volume != 0 || !second[1].What.HasVolume() || second[2].MODEffect != 0xe00 || second[3].MODEffect != 0xe01 {
		t.Fatal("incorrect sample-relative volume, slide continuation or filter")
	}

	if third[0].What != 0 || !third[1].What.HasVolume() || third[1].Volume != 0 {
		t.Fatal("empty note and note cut were not distinguished")
	}

	dsmRender(t, data, 12)
}

func TestSoundFXInvalid(t *testing.T) {
	for _, slots := range []int{15, 31} {
		raw := sfxFixture(slots)
		magic := slots * 4
		orders := magic + 20 + 30*slots
		patterns := orders + 130
		if slots == 31 {
			patterns += 4
		}

		for _, end := range []int{magic + 3, orders - 1, patterns - 1, patterns + 2047, len(raw) - 1} {
			if _, err := SoundFX(bytes.NewReader(raw[:end]), nil); err == nil {
				t.Fatalf("accepted %d-slot file truncated at %d",
					slots,
					end)
			}
		}

		for offset, value := range map[int][]byte{
			0:          {0, 2, 0, 1},
			magic:      {'X'},
			magic + 4:  {0, 177},
			magic + 43: {6},
			orders:     {129},
			orders + 2: {0xff},
			patterns:   {0x21},
		} {
			bad := bytes.Clone(raw)
			copy(bad[offset:], value)
			if _, err := SoundFX(bytes.NewReader(bad), nil); err == nil {
				t.Fatalf("accepted %d-slot file with invalid byte at %d",
					slots,
					offset)
			}
		}
	}
}
