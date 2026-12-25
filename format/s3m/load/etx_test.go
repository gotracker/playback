package load

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	s3mSettings "github.com/gotracker/playback/format/s3m/settings"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice/loop"
)

const (
	etxTestBank   = 48
	etxTestOrders = etxTestBank + 128*32 + 32
	etxTestEvents = etxTestOrders + 1024 + 8
	etxTestPCM    = etxTestEvents + 2048 + 16
)

func etxFixture() []byte {
	raw := make([]byte, etxTestPCM+24)
	copy(raw, "EASYTRAX 1.0\x01\x00")
	raw[14], raw[15] = 125, 1
	put := binary.LittleEndian.PutUint32
	put(raw[16:], etxTestOrders)
	put(raw[20:], etxTestEvents)
	put(raw[24:], etxTestBank)
	put(raw[28:], etxTestPCM)
	copy(raw[etxTestOrders:], []byte{0, 1, 1, 0xff, 0x80})
	first := raw[etxTestBank:]
	copy(first, "first")
	put(first[17:], 4)
	put(first[21:], 0xffffffff)
	put(first[25:], 8363)
	first[29] = 244
	last := first[127*32:]
	copy(last, "last")
	put(last[13:], 16)
	put(last[17:], 8)
	put(last[21:], 2)
	put(last[25:], 8000)
	last[29], last[30] = 12, 206
	copy(raw[etxTestPCM:], []byte{128, 129, 130, 131})
	copy(raw[etxTestPCM+16:], []byte{192, 64, 192, 192, 192, 64, 64, 64})
	events := raw[etxTestEvents:]
	copy(events, []byte{24, 255, 127, 99, 1, 63, 0, 0, 0xff, 0, 0, 0, 96, 22, 0, 0})
	copy(events[16:], []byte{0xfe, 1, 0, 0})
	events[48] = 0xff
	events[1024+16], events[1024+32] = 0xfe, 0xff
	return raw
}

func etxPlayer(t *testing.T, data song.Data) ultMachine {
	t.Helper()
	var user settings.UserSettings
	user.Reset()
	player, err := machine.NewMachine(data, user)
	if err != nil && err.Error() == "could not identify machine type from song parameters" {
		machine.RegisterMachine(s3mSettings.GetMachineSettings(false))
		player, err = machine.NewMachine(data, user)
	}

	if err != nil {
		t.Fatal(err)
	}

	return player.(ultMachine)
}

func TestEasyTraxPlayback(t *testing.T) {
	loaded, err := EasyTrax(bytes.NewReader(etxFixture()), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	if data.NumChannels != 4 || data.InitialTempo != 6 || data.InitialBPM != 125 || len(data.Instruments) != 128 || !slices.Equal(data.OrderList, []index.Pattern{0, 1, 1}) {
		t.Fatal("EasyTrax section offsets, timing or order terminator")
	}

	first, last := data.Instruments[0], data.Instruments[127]
	if first.SampleRate != 4182 || last.SampleRate != 15545 || last.Static.Name != "last" {
		t.Fatalf("EasyTrax transposition and finetune: %v, %v",
			first.SampleRate,
			last.SampleRate)
	}

	oneShot := first.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
	pcm := last.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
	repeat := pcm.SustainLoop.(*loop.Normal)
	if frame, err := pcm.Sample.Read(); err != nil || frame.Get(0) != 0.5 || oneShot.SustainLoop.Enabled() || repeat.Begin != 2 || repeat.End != 8 {
		t.Fatal("EasyTrax unsigned PCM, relative offset or loop")
	}

	row := data.Patterns[0][0].(*etxRow).Row
	if row[0].Note != 0x40 || row[0].Instrument != 128 || row[0].Volume != 64 || row[1].Note != 0x21 || row[1].Volume != 32 || row[2].HasNote() || row[3].Volume != 11 {
		t.Fatal("EasyTrax four-channel pitch, volume or instrument decoding")
	}

	if frames := amfPlayRow(t, data, 6); frames != 5760 {
		t.Fatalf("EasyTrax row lasted %d frames", frames)
	}

	player := etxPlayer(t, data)
	for tick := range 31 {
		if err := player.Advance(); err != nil {
			t.Fatal(err)
		}

		if tick == 0 {
			if pitch, err := player.GetChannelPeriod(0); err != nil || pitch != 921 {
				t.Fatalf("EasyTrax tuned period: %v", pitch)
			}

			if pitch, err := player.GetChannelPeriod(3); err != nil || pitch != 218 {
				t.Fatalf("EasyTrax high note limit: %v", pitch)
			}
		}

		want := 64 - 2*max(0, min(tick-5, 18))
		if got, err := player.GetChannelVolume(0); err != nil || int(got) != want {
			t.Fatalf("EasyTrax fade at tick %d: got %d, want %d",
				tick,
				got,
				want)
		}

		if tick == 18 && player.GetPosition().Order != 1 || tick == 30 && player.GetPosition().Order != 2 {
			t.Fatalf("EasyTrax break placed on wrong row: %+v", player.GetPosition())
		}
	}
}

func TestEasyTraxLongSequence(t *testing.T) {
	raw := etxFixture()
	clear(raw[etxTestOrders : etxTestOrders+1024])
	raw[etxTestOrders+1023] = 1
	loaded, err := EasyTrax(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	last, err := data.GetPatternByOrder(255)
	if err != nil || len(data.OrderList) != 256 || len(last) != 11 || len(data.Patterns[data.OrderList[0]]) != 12 {
		t.Fatal("lost EasyTrax patterns when packing all 1024 orders")
	}
}

func TestEasyTraxReject(t *testing.T) {
	raw := etxFixture()
	for _, end := range []int{31, etxTestOrders + 1023, etxTestEvents + 2047, len(raw) - 1} {
		if _, err := EasyTrax(bytes.NewReader(raw[:end]), nil); err == nil {
			t.Fatalf("accepted truncated EasyTrax at %d", end)
		}
	}

	for offset, value := range map[int]byte{13: 1, 14: 0, 15: 128, 18: 128, 23: 1, 24: 31, 31: 255, etxTestOrders: 2, etxTestOrders + 1: 128, etxTestEvents + 2: 128, etxTestBank + 16: 255, etxTestBank + 20: 255, etxTestBank + 127*32 + 21: 8} {
		bad := slices.Clone(raw)
		bad[offset] = value
		if _, err := EasyTrax(bytes.NewReader(bad), nil); err == nil {
			t.Fatalf("accepted invalid EasyTrax field at %d", offset)
		}
	}
}
