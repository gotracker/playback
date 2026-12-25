package load

import (
	"bytes"
	"slices"
	"testing"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
)

func TestIceHeader(t *testing.T) {
	for _, magic := range []string{"MTN\x00", "IT10", "MTN ", "M.K."} {
		raw := make([]byte, 1468)
		raw[950], raw[951], raw[952] = 1, 2, 1
		copy(raw[1464:], magic)
		var header iceHeader
		err := header.read(bytes.NewReader(raw))
		valid := magic == "MTN\x00" || magic == "IT10"
		if (err == nil) != valid {
			t.Fatalf("marker %q: %v",
				magic,
				err)
		}

		raw[952] = 2
		if err := header.read(bytes.NewReader(raw)); err == nil {
			t.Fatal("accepted a track starting at the sample payload")
		}
	}
}

func iceFixture(magic string) []byte {
	const trackSize = 64 * 4
	raw := make([]byte, 1468+3*trackSize)
	copy(raw, "Ice swing   ")
	copy(raw[20:], "pulse")
	raw[43], raw[45], raw[49] = 8, 48, 8
	raw[950], raw[951] = 2, 3
	copy(raw[952:], []byte{1, 0, 2, 0, 0, 1, 0, 1})
	copy(raw[1464:], magic)
	notes := raw[1468+trackSize:]
	copy(notes, []byte{1, 0xac, 0x18, 0x80, 0, 0, 0x0e, 0x91})
	speeds := notes[trackSize:]
	copy(speeds, []byte{0, 0, 0x0f, 0x23})
	copy(speeds[3*4:], []byte{0, 0, 0x0f, 0x50, 0, 0, 0x0f, 0x44, 0, 0, 0x0f, 4})
	copy(speeds[63*4:], []byte{0, 0, 0x0f, 0x36})
	return append(raw, 0, 32, 64, 96, 127, 96, 64, 32, 0, 224, 192, 160, 128, 160, 192, 224)
}

func TestIceSharedTracksAndSpeed(t *testing.T) {
	for _, magic := range []string{"MTN\x00", "IT10"} {
		loaded, err := Ice(bytes.NewReader(iceFixture(magic)), nil)
		if err != nil {
			t.Fatal(err)
		}

		data := loaded.(*layout.Song)
		if data.Name != "Ice swing" || !data.Amiga || data.NumChannels != 4 || data.InitialTempo != 6 || data.InitialBPM != 125 || !slices.Equal(data.OrderList, []index.Pattern{0, 1}) || len(data.Patterns) != 2 || len(data.Instruments) != 31 {
			t.Fatalf("incorrect header for %q", magic)
		}

		first := data.Patterns[0][0].(layout.Row)
		second := data.Patterns[1][0].(layout.Row)
		if first[0].Instrument != 1 || first[0].MODPeriod != 428 || first[0].MODEffect != 0 || first[2].MODEffect != 0xf02 || second[1].MODPeriod != 428 || second[3].Instrument != 1 || second[0].MODEffect != 0xf06 {
			t.Fatalf("shared track or swing lost: %v / %v",
				first,
				second)
		}

		amfPlayRow(t, data, 2)
		var user settings.UserSettings
		user.Reset()
		player, err := machine.NewMachine(data, user)
		if err != nil {
			t.Fatal(err)
		}

		position := player.(interface{ GetPosition() machine.Position }).GetPosition
		for row, speed := range []int{2, 3, 2, 5, 4, 4} {
			for tick := range speed {
				if err := player.Advance(); err != nil {
					t.Fatal(err)
				}

				if got := position(); int(got.Row) != row || got.Tick != tick {
					t.Fatalf("%q: want row %d tick %d, got %+v",
						magic,
						row,
						tick,
						got)
				}
			}
		}
	}
}

func TestIceInvalid(t *testing.T) {
	raw := iceFixture("IT10")
	for _, end := range []int{1467, 1468 + 3*256 - 1, len(raw) - 1} {
		if _, err := Ice(bytes.NewReader(raw[:end]), nil); err == nil {
			t.Fatalf("accepted truncation at %d", end)
		}
	}

	for offset, value := range map[int]byte{950: 129, 951: 0, 1463: 4, 1468 + 256: 0x21} {
		bad := bytes.Clone(raw)
		bad[offset] = value
		if _, err := Ice(bytes.NewReader(bad), nil); err == nil {
			t.Fatalf("accepted invalid byte at %d", offset)
		}
	}
}
