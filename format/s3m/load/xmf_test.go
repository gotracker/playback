package load

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/voice/loop"
)

func TestXMFProbe(t *testing.T) {
	var prefix [1084]byte
	prefix[0], prefix[10], prefix[15] = 3, 16, 100
	if !LooksLikeXMF(prefix[:]) || LooksLikeXMF(prefix[:1072]) || LooksLikeXMF([]byte("XMF_2.00")) {
		t.Fatal("unexpected XMF identification")
	}

	prefix[1+66*16+13] = 0x10
	if LooksLikeXMF(prefix[:]) {
		t.Fatal("accepted ping-pong without a loop in the final complete header")
	}
}

func xmfFixture(variant byte, channels int) []byte {
	raw := make([]byte, 4355+channels+2*64*channels*6)
	raw[0] = variant
	first := raw[1:17]
	first[0], first[3], first[6], first[9] = 1, 9, 50, 60
	first[12], first[13] = 255, 8
	binary.LittleEndian.PutUint16(first[14:], 9000)
	last := raw[1+39*16:]
	last[3], last[6], last[9] = 4, 125, 135
	last[12], last[13] = 128, 0x1c
	binary.LittleEndian.PutUint16(last[14:], 12000)
	raw[4097], raw[4098], raw[4099] = 1, 0, 255
	raw[4353], raw[4354] = byte(channels-1), 1
	raw[4355+channels-1] = 15
	events := raw[4355+channels:]
	copy(events, []byte{37, 40, 0x0b, 0x10, 0x25, 0})
	copy(events[6*channels:], []byte{0, 0, 0x11, 0x12, 0xff, 0x43})
	copy(events[12*channels:], []byte{0, 0, 0x0f, 0, 0, 0x20})
	copy(events[64*6*channels+(channels-1)*6:], []byte{25, 1, 0x0c, 0x0f, 3, 128})
	raw = append(raw, 0xc0, 64, 64, 64, 64, 64, 192, 192, 192, 192)
	return append(raw, 1, 64, 2, 64, 0, 64, 0, 192, 0, 192)
}

func TestXMFReservedPattern(t *testing.T) {
	for _, count := range []int{255, 256} {
		raw := xmfFixture(xmfGame, 1)
		raw[xmfCounts+1] = byte(count - 1)
		const patterns = xmfCounts + 3
		raw = slices.Insert(raw, patterns, make([]byte, (count-2)*xmfRows*xmfCellSize)...)
		copy(raw[xmfOrders:], []byte{253, 255, 254})
		loaded, err := XMF(bytes.NewReader(raw), nil)
		if err != nil {
			t.Fatal(err)
		}

		if got := loaded.(*layout.Song).OrderList; !slices.Equal(got, []index.Pattern{253}) {
			t.Fatalf("%d patterns: got orders %v, want [253]", count, got)
		}

		raw[xmfOrders] = 254
		if _, err := XMF(bytes.NewReader(raw), nil); err != errInvalidModule {
			t.Fatalf("%d patterns: expected reserved pattern rejection, got %v", count, err)
		}
	}
}

func TestXMFVariants(t *testing.T) {
	for _, test := range []struct {
		variant  byte
		channels int
		rate     int
		gain     float32
		timing   byte
	}{
		{2, 1, 8363, 0.375, 'A'},
		{3, 32, 9000, 1.5, 'A'},
		{4, 4, 9000, 0.375, 'T'},
	} {
		raw := xmfFixture(test.variant, test.channels)
		if !LooksLikeXMF(raw[:1084]) {
			t.Fatalf("missed XMF type %d", test.variant)
		}

		loaded, err := XMF(bytes.NewReader(raw), nil)
		if err != nil {
			t.Fatal(err)
		}

		data := loaded.(*layout.Song)
		last := test.channels - 1
		if data.NumChannels != test.channels || len(data.Instruments) != 40 || !slices.Equal(data.OrderList, []index.Pattern{1, 0}) || data.ChannelSettings[last].InitialPanning != panning.FromMOD(255) {
			t.Fatalf("XMF type %d layout", test.variant)
		}

		if data.InitialTempo != 6 || data.InitialBPM != 125 || float32(data.SampleMix.PreAmp) != test.gain || int(data.Instruments[0].SampleRate) != test.rate {
			t.Fatalf("XMF type %d timing, gain or tuning", test.variant)
		}

		rowAt := func(pattern, line int) layout.Row {
			row := data.Patterns[pattern][line]
			if extended, ok := row.(*xmfRow); ok {
				return extended.Row
			}

			return row.(layout.Row)
		}

		first := rowAt(1, 0)[last]
		if first.Note != 0x40 || first.Instrument != 1 || first.Volume != 32 || first.Command != 'A'-'@' || first.Info != 3 {
			t.Fatalf("bad XMF note and paired volume/speed: %+v", first)
		}

		pair := data.Patterns[0][0].(*xmfRow).extra[0]
		if pair.Note != 0x50 || pair.Instrument != 40 || pair.Command != 'B'-'@' || pair.Info != 1 || pair.other != 'S' || pair.param != 0x85 {
			t.Fatalf("XMF jump and pan: %+v", pair)
		}

		retrig := data.Patterns[0][1].(*xmfRow).Row[0]
		if retrig.Command != channel.MODRetriggerCommand || retrig.Info != 3 || rowAt(0, 2)[0].Command != test.timing-'@' {
			t.Fatalf("XMF type %d extended effect or F20", test.variant)
		}

		pcm := data.Instruments[0].Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
		repeat := pcm.SustainLoop.(*loop.Normal)
		if frame, err := pcm.Sample.Read(); err != nil || frame.Get(0) != -0.5 || repeat.Begin != 2 || repeat.End != 10 {
			t.Fatal("XMF signed 8-bit PCM or normal loop")
		}

		wide := data.Instruments[39].Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
		ping := wide.SustainLoop.(*loop.PingPong)
		if frame, err := wide.Sample.Read(); err != nil || float32(frame.Get(0)) != 16385.0/32768 || wide.Sample.Length() != 5 || ping.Begin != 1 || ping.End != 5 {
			t.Fatal("XMF sequential signed 16-bit PCM or ping-pong loop")
		}

		if frames := amfPlayRow(t, data, 3); frames != 2880 {
			t.Fatalf("XMF first row lasted %d frames", frames)
		}
	}
}

func TestXMFTuningAndPortamento(t *testing.T) {
	for _, variant := range []byte{2, 3, 4} {
		raw := xmfFixture(variant, 1)
		events := raw[4356+64*6:]
		copy(events[6:], []byte{37, 0, 3, 0, 0, 4})
		copy(events[18:], []byte{25, 1, 0, 0, 0, 0})
		data, err := XMF(bytes.NewReader(raw), nil)
		if err != nil {
			t.Fatal(err)
		}

		player := etxPlayer(t, data)
		start := 1712 * 8363 / 9000
		if variant == 2 {
			start = 1712
		}

		for tick := range 11 {
			if err := player.Advance(); err != nil {
				t.Fatal(err)
			}

			steps := max(0, min(tick-3, 2))
			if variant != 4 {
				steps += max(0, tick-6)
			}

			if tick >= 9 {
				steps = 0
			}

			want := start - steps*16
			if got, err := player.GetChannelPeriod(0); err != nil || int(got) != want {
				t.Fatalf("XMF type %d tick %d: period %d, want %d",
					variant,
					tick,
					got,
					want)
			}
		}
	}
}

func TestXMFModeEffects(t *testing.T) {
	const firstRow = xmfCounts + 3 + xmfRows*xmfCellSize
	for _, variant := range []byte{xmfOldDemo, xmfGame, xmfDemo} {
		for _, slide := range []byte{0x0f, 0xf0} {
			raw := xmfFixture(variant, 1)
			copy(raw[firstRow+xmfCellSize:], []byte{0, 0, 0x0a, 0, 0, slide})
			copy(raw[firstRow+2*xmfCellSize:], []byte{37, 1, 0x0f, 0x0e, 0xd0, 3})
			data, err := XMF(bytes.NewReader(raw), nil)
			if err != nil {
				t.Fatal(err)
			}

			player := etxPlayer(t, data)
			for tick := range 7 {
				if err := player.Advance(); err != nil {
					t.Fatal(err)
				}

				if tick >= 3 && tick < 6 {
					want := 32 + (tick-3)*(int(slide>>4)-int(slide&15))
					if level, err := player.GetChannelVolume(0); err != nil || int(level) != want {
						t.Errorf("XMF type %d A%02X tick %d: volume %d, want %d (err %v)", variant, slide, tick-3, level, want, err)
					}
				}
			}

			want := 856
			if variant != xmfOldDemo {
				want = want * 8363 / 9000
			}

			if pitch, err := player.GetChannelPeriod(0); err != nil || int(pitch) != want {
				t.Errorf("XMF type %d ED0: first-tick period %d, want %d (err %v)", variant, pitch, want, err)
			}
		}
	}
}

func TestXMFGlideAcrossJump(t *testing.T) {
	const eventsOffset = xmfCounts + 3
	for _, variant := range []byte{xmfOldDemo, xmfGame, xmfDemo} {
		raw := xmfFixture(variant, 1)
		destination := raw[eventsOffset : eventsOffset+xmfRows*xmfCellSize]
		clear(destination)
		source := raw[eventsOffset+len(destination):]
		copy(source[xmfCellSize:], []byte{37, 0, 3, 0, 0, 4})
		copy(source[2*xmfCellSize:], []byte{0, 0, 0x0b, 0, 0, 0})
		copy(source[3*xmfCellSize:], []byte{25, 1, 0, 0, 0, 0})
		data, err := XMF(bytes.NewReader(raw), nil)
		if err != nil {
			t.Fatal(err)
		}

		player := etxPlayer(t, data)
		for range 10 {
			if err := player.Advance(); err != nil {
				t.Fatal(err)
			}
		}

		if pos := player.GetPosition(); pos.Order != 1 || pos.Row != 0 || pos.Tick != 0 {
			t.Fatalf("unexpected jump destination: %+v", pos)
		}

		before, err := player.GetChannelPeriod(0)
		if err != nil {
			t.Fatal(err)
		}

		if err := player.Advance(); err != nil {
			t.Fatal(err)
		}

		want := before
		if variant != xmfDemo {
			want -= 16
		}

		if got, err := player.GetChannelPeriod(0); err != nil || got != want {
			t.Fatalf("XMF type %d after jump: period %d, want %d (err %v)",
				variant,
				got,
				want,
				err)
		}
	}
}

func TestXMFReject(t *testing.T) {
	const events = 4355 + 4
	raw := xmfFixture(3, 4)
	for _, end := range []int{0, 1084, 4354, events - 1, len(raw) - 21, len(raw) - 1} {
		if _, err := XMF(bytes.NewReader(raw[:end]), nil); err == nil {
			t.Fatalf("accepted truncated XMF at %d", end)
		}
	}

	for offset, value := range map[int]byte{0: 5, 1: 9, 4: 10, 7: 61, 14: 0x10, 16: 0, 1 + 39*16 + 9: 134, 4094: 1, 4097: 2, 4353: 32, 4355: 16, events + 2: 0x13, events + 3: 0xff} {
		bad := slices.Clone(raw)
		bad[offset] = value
		if _, err := XMF(bytes.NewReader(bad), nil); err == nil {
			t.Fatalf("accepted malformed XMF at %d", offset)
		}
	}

	for _, prefix := range [][]byte{[]byte("XMF_2.00"), {2}, {3}, {4}} {
		bad := make([]byte, len(raw))
		copy(bad, prefix)
		if _, err := XMF(bytes.NewReader(bad), nil); err == nil {
			t.Fatalf("accepted unrelated XMF %x", prefix)
		}
	}
}
