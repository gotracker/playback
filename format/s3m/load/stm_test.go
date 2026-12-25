package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"slices"
	"testing"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/song"
)

func TestSTMTiming(t *testing.T) {
	for _, test := range []struct {
		value, version byte
		speed, bpm     int
	}{
		{0, 21, 6, 125},
		{0x68, 21, 6, 118},
		{68, 20, 6, 118},
		{35, 0, 3, 115},
		{0x1f, 21, 1, 10},
	} {
		if speed, bpm := stmTiming(test.value, test.version); speed != test.speed || bpm != test.bpm {
			t.Errorf("version 2.%02d timing %02x: got %d/%d, want %d/%d",
				test.version,
				test.value,
				speed,
				bpm,
				test.speed,
				test.bpm)
		}
	}
}

func stmFixture(version, stop byte) []byte {
	raw := make([]byte, 0x710)
	copy(raw, "ST2 clock")
	copy(raw[20:], "WUZAMOD!")
	copy(raw[28:], []byte{0x1a, 2, 2, version, 0x68, 1, 45})
	for number, offset := range []uint16{0x70, 0x69} {
		slot := raw[48+number*32:]
		copy(slot, "kick.raw")
		binary.LittleEndian.PutUint16(slot[14:], offset)
		copy(slot[16:], []byte{16, 0, 2, 0, 16, 0, 56})
		binary.LittleEndian.PutUint16(slot[24:], 8363)
		copy(raw[int(offset)*16:], bytes.Repeat([]byte{byte(64 + number*128)}, 16))
	}

	copy(raw[1040:], []byte{0, stop, 0, 0x91})
	start := 1168
	if version == 0 {
		start = 1104
	}

	if version < 21 {
		raw[32] = 68
	}

	events := raw[start:]
	copy(events, bytes.Repeat([]byte{0xfc}, 300))
	copy(events, []byte{0x20, 8, 0x81, 0x35, 0x13, 16, 0x60, 0, 0x07, 11, 0x50, 0, 0x32, 8, 0x80, 0, 0xfd, 0xfb, 0xff, 7, 0xf4, 0x43})
	if version < 21 {
		events[3] = 35
	}

	return raw
}

func TestSTM(t *testing.T) {
	for _, version := range []byte{0, 10, 20, 21} {
		raw := stmFixture(version, 99)
		if version == 0 {
			raw[1041] = 0xff
		}

		if !LooksLikeSTM(raw[:1084]) {
			t.Fatal("missed STM prefix")
		}

		loaded, err := STM(bytes.NewReader(raw), nil)
		if err != nil {
			t.Fatal(err)
		}

		data := loaded.(*layout.Song)
		if data.Name != "ST2 clock" || data.NumChannels != 4 || !slices.Equal(data.OrderList, []index.Pattern{0}) || data.InitialTempo != 6 || data.InitialBPM != 117 || data.Timing.Fraction != 6677 {
			t.Fatalf("wrong sequence or clock for 2.%02d", version)
		}

		if version <= 10 && data.GlobalVolume != 64 || version > 10 && data.GlobalVolume != 45 {
			t.Fatalf("unexpected global volume %d", data.GlobalVolume)
		}

		row := data.Patterns[0][0].(layout.Row)
		if len(row) != 4 || row[0].Note != 0x40 || row[1].Note != 0x33 || row[2].Note != 0x27 || row[3].Note != 0x52 || row[1].Instrument != 2 || row[2].Volume != 43 {
			t.Fatalf("unexpected STM notes: %+v", row)
		}

		next := data.Patterns[0][1].(layout.Row)
		if next[0].Note != 0xfe || next[1].Note != 0x20 || !next[1].HasVolume() || next[2].HasVolume() || next[2].Info != 3 || next[3].HasNote() {
			t.Fatalf("incorrect packed STM cells: %+v", next)
		}

		for number, want := range []float32{0.5, -0.5} {
			inst := data.Instruments[number]
			pcm := inst.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
			frame, err := pcm.Sample.Read()
			if err != nil || float32(frame.Get(0)) != want || inst.SampleRate != 8363 || pcm.Sample.Length() != 16 {
				t.Fatalf("wrong signed sample at paragraph pointer for instrument %d", number+1)
			}
		}

		if frames := amfPlayRow(t, data, 3); frames != 3*(120000/115) {
			t.Fatalf("STM A35 duration: %d frames", frames)
		}
	}
}

func TestSTMAndSTXVibratoDepth(t *testing.T) {
	for _, packed := range []bool{false, true} {
		load := func(param byte) *layout.Song {
			t.Helper()
			var loaded song.Data
			var err error
			wave := bytes.Repeat([]byte{64, 64, 192, 192}, 4)
			if packed {
				raw := stxFixture(false)
				raw[43], raw[378], raw[379] = 0x60, 8, param
				copy(raw[1056:], wave)
				loaded, err = STX(bytes.NewReader(raw), nil)
			} else {
				raw := stmFixture(21, 99)
				raw[1170], raw[1171] = 0x88, param
				copy(raw[0x700:], wave)
				loaded, err = STM(bytes.NewReader(raw), nil)
			}

			if err != nil {
				t.Fatal(err)
			}

			return loaded.(*layout.Song)
		}

		actual := load(0x43)
		regular, doubled := load(0x43), load(0x46)
		regular.ChannelSettings[0].Memory.Shared.ST2Vibrato = false
		doubled.ChannelSettings[0].Memory.Shared.ST2Vibrato = false
		got := dsmRender(t, actual, 6)
		if !slices.Equal(got, dsmRender(t, doubled, 6)) || slices.Equal(got, dsmRender(t, regular, 6)) {
			t.Fatalf("STX=%t: H43 did not apply double vibrato depth", packed)
		}
	}
}

func stmCheckEnd(t *testing.T, data song.Data, ticks int) {
	t.Helper()
	var user settings.UserSettings
	user.Reset()
	player, err := machine.NewMachine(data, user)
	if err != nil {
		t.Fatal(err)
	}

	for tick := range ticks {
		if err := player.Advance(); err != nil {
			t.Fatalf("stopped early at tick %d: %v",
				tick,
				err)
		}
	}

	if err := player.Advance(); !errors.Is(err, song.ErrStopSong) {
		t.Fatalf("expected order termination after %d ticks, got %v",
			ticks,
			err)
	}
}

func TestSTMOrderEnd(t *testing.T) {
	for _, stop := range []byte{99, 0xff} {
		raw := stmFixture(21, stop)
		raw[1168+2] = 0x80
		data, err := STM(bytes.NewReader(raw), nil)
		if err != nil {
			t.Fatal(err)
		}

		if frames := amfPlayRow(t, data, 6); frames != 6*(48000*507/23863) {
			t.Fatalf("initial STM timing 68: %d frames", frames)
		}

		stmCheckEnd(t, data, 64*6)
	}
}

func TestSTMPackedRowTiming(t *testing.T) {
	for _, test := range []struct {
		value      byte
		full       bool
		speed, bpm int
	}{
		{0x1f, false, 1, 10},
		{0x35, true, 3, 115},
	} {
		raw := stmFixture(21, 99)
		row := raw[1168:]
		row[3] = test.value
		if test.full {
			for lane := 1; lane < 4; lane++ {
				row[lane*4+2] |= 4
				row[lane*4+3] = 1
			}
		}

		data, err := STM(bytes.NewReader(raw), nil)
		if err != nil {
			t.Fatal(err)
		}

		if frames := amfPlayRow(t, data, test.speed); frames != test.speed*(120000/test.bpm) {
			t.Fatalf("wrong duration for packed timing %02x: %d frames",
				test.value,
				frames)
		}
	}
}

func TestSTMRejectInvalid(t *testing.T) {
	raw := stmFixture(21, 99)
	for _, end := range []int{0, 47, 1039, 1167, 1430, len(raw) - 1} {
		if _, err := STM(bytes.NewReader(raw[:end]), nil); err == nil {
			t.Fatalf("accepted truncated STM at %d", end)
		}
	}

	for _, offset := range []int{20, 28, 29, 30, 31, 33, 34, 60, 62, 1040} {
		bad := slices.Clone(raw)
		bad[offset] = 0x90
		if offset < 48 && LooksLikeSTM(bad) {
			t.Fatalf("detected invalid STM header at %d", offset)
		}

		if _, err := STM(bytes.NewReader(bad), nil); err == nil {
			t.Fatalf("accepted invalid STM at %d", offset)
		}
	}
}
