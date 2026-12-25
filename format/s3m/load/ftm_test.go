package load

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
)

func ftmFixture(repeats uint16, script []byte) []byte {
	raw := make([]byte, 82+32)
	copy(raw, "FTMN\x03")
	raw[5], raw[7] = 1, 4
	binary.BigEndian.PutUint16(raw[8:], 14209)
	copy(raw[11:], []byte{0xff, 63, 1, 6, 16})
	copy(raw[16:], "Nested")
	copy(raw[82:], "pulse")
	if script != nil {
		raw[80] = 1
		raw = binary.BigEndian.AppendUint16(raw, uint16(len(script)/4))
		raw = binary.BigEndian.AppendUint16(raw, 3)
		raw = append(raw, script...)
	}

	track := func(gap uint16, cells ...uint16) {
		raw = binary.BigEndian.AppendUint16(raw, gap)
		raw = binary.BigEndian.AppendUint32(raw, uint32(2*len(cells)))
		for _, cell := range cells {
			raw = binary.BigEndian.AppendUint16(raw, cell)
		}
	}

	track(0, 0xe000|repeats<<6, 0xf02f, 0xe000)
	track(15, 0xf010, 0xe080, 0xe000)
	track(0, 0xb0c0)
	for range 4 {
		track(0)
	}

	track(0, 0xa04d, 0xc059, 0xd040)
	return append(raw, 0, 0, 0, 4, 64, 64, 64, 64, 192, 192, 192, 192)
}

func TestFTMNested(t *testing.T) {
	raw := ftmFixture(2, nil)
	loaded, err := FTM(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	want := []index.Pattern{0, 1, 2, 1, 2, 3, 0, 1, 2, 1, 2, 3}
	if data.NumChannels != 8 || data.InitialBPM != 125 || data.InitialTempo != 6 || data.Name != "Nested" || !slices.Equal(data.OrderList, want) || len(data.Patterns[0]) != 16 {
		t.Fatalf("incorrect FTM song or nested order list: %v", data.OrderList)
	}

	dsmRender(t, loaded, 6)
	stmCheckEnd(t, loaded, 96*len(want))
	for _, bad := range [][]byte{ftmFixture(63, nil), raw[:81], raw[:131], raw[:len(raw)-1]} {
		if _, err := FTM(bytes.NewReader(bad), nil); err == nil {
			t.Fatal("accepted over-limit repeats or truncated FTM")
		}
	}
}

func TestFTMSameTickVoiceCommands(t *testing.T) {
	const (
		play       = 18
		stop       = 19
		selectLane = 56
	)
	var effects [64][]byte
	effects[0] = []byte{
		stop, 0, 0, 0,
		play, 0, 0, 0,
		selectLane, 0, 0, 7,
		play, 0, 0, 0,
		stop, 0, 0, 0,
	}
	var voices [ftmChannels]ftmVoice
	voices[0].active = true
	var event ftmTick
	budget := len(effects[0]) / 4
	if err := voices[0].run(&voices, &effects, &event, &budget); err != nil {
		t.Fatal(err)
	}

	if event.play != 1<<0 || event.cut != 1<<7 {
		t.Fatalf("want play on lane 0 and stop on lane 7, got play=%08b stop=%08b",
			event.play,
			event.cut)
	}
}

func TestFTMEffectTiming(t *testing.T) {
	script := []byte{60, 0, 0, 3, 1, 0, 0, 49, 60, 0, 0, 2, 5, 0, 0, 0}
	raw := ftmFixture(2, script)
	raw[11] = 0xfe
	data, err := FTM(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	amfPlayRow(t, data, 3)
	stmCheckEnd(t, data, 2*(16*3+80*2))
	var user settings.UserSettings
	user.Reset()
	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	state := player.(stmMachine)
	initial := 0
	for tick := range 9 {
		if err := player.Advance(); err != nil {
			t.Fatal(err)
		}

		pitch, err := state.GetChannelPeriod(7)
		if err != nil {
			t.Fatal(err)
		}

		if tick == 0 {
			initial = int(pitch)
		}

		if tick == 5 && (initial == 0 || int(pitch)*2 < initial-1 || int(pitch)*2 > initial+1) {
			t.Fatalf("octave bend: %d to %d",
				initial,
				pitch)
		}

		if tick >= 6 {
			level, err := state.GetChannelVolume(7)
			if err != nil || int(level) != 64*(8-tick)/3 {
				t.Fatalf("fade tick %d: %d, %v",
					tick,
					level,
					err)
			}
		}
	}

	if _, err := FTM(bytes.NewReader(ftmFixture(2, []byte{2, 0, 0, 0})), nil); err == nil {
		t.Fatal("accepted an unbounded zero-wait script")
	}
}
