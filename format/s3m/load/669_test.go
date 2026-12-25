package load

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
)

func composer669Fixture(signature string) []byte {
	raw := make([]byte, 497+25)
	copy(raw, signature+"Speed test")
	raw[110], raw[111], raw[112] = 1, 2, 1
	copy(raw[113:241], bytes.Repeat([]byte{0xff}, 128))
	raw[113], raw[114] = 1, 0
	raw[241], raw[242] = 4, 3
	raw[369], raw[370] = 0, 1
	copy(raw[497:], "sample")
	raw[510], raw[518] = 8, 8
	patterns := bytes.Repeat([]byte{0xff}, 2*1536)
	for lane := range 8 {
		patterns[3*lane+2] = 0x31
	}

	copy(patterns[1536+7*3:], []byte{96, 15, 0x72})
	copy(patterns[1536+24+7*3:], []byte{0xfe, 7, 0x52})
	raw = append(raw, patterns...)
	return append(raw, 192, 192, 192, 192, 64, 64, 64, 64)
}

func TestComposer669(t *testing.T) {
	for _, signature := range []string{"if", "JN"} {
		raw := composer669Fixture(signature)
		loaded, err := Composer669(bytes.NewReader(raw), nil)
		if err != nil {
			t.Fatal(err)
		}

		data := loaded.(*layout.Song)
		if data.Name != "Speed test" || data.NumChannels != 8 || data.RestartOrder != 1 || data.InitialBPM != 78 || data.InitialTempo != 3 || len(data.OrderList) != 2 || len(data.Patterns[1]) != 2 || len(data.Patterns[0]) != 1 {
			t.Fatal("incorrect 669 order, speed, channels or breaks")
		}

		cell := data.Patterns[1][0].(layout.Row)[7]
		if cell.Note != 0x40 || cell.Instrument != 1 || cell.Volume != 64 || (cell.Command == 'Q'-'@') != (signature == "JN") {
			t.Fatal("incorrect eighth channel or UNIS retrigger")
		}

		const ticks = 3 + 2 + 4
		dsmRender(t, loaded, ticks)
		stmCheckEnd(t, loaded, ticks)
		var user settings.UserSettings
		user.Reset()
		user.SongLoopCount = 1
		player, err := machine.NewMachine(data, user)
		if err != nil {
			t.Fatal(err)
		}

		for range ticks + 1 {
			if err := player.Advance(); err != nil {
				t.Fatal(err)
			}
		}

		if position := player.(stmMachine).GetPosition(); position != (machine.Position{Order: 1}) {
			t.Fatalf("669 restarted at %+v", position)
		}

		for _, size := range []int{496, 521, 522 + 1535, len(raw) - 1} {
			if _, err := Composer669(bytes.NewReader(raw[:size]), nil); err == nil {
				t.Errorf("accepted 669 truncation at %d", size)
			}
		}

		binary.LittleEndian.PutUint32(raw[510:], 1<<30)
		if _, err := Composer669(bytes.NewReader(raw), nil); err == nil {
			t.Fatal("accepted oversized sample")
		}
	}
}
