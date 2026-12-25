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
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
)

func pumaFixture() []byte {
	raw := make([]byte, 80)
	copy(raw, "Puma")
	copy(raw[12:], []byte{0, 2, 0, 4, 0, 3})
	binary.BigEndian.PutUint32(raw[20:], 1024)
	binary.BigEndian.PutUint32(raw[24:], 320)
	copy(raw[60:], []byte{0, 64, 0, 64})
	raw = append(raw,
		1, 0, 0, 0, 1, 2, 2, 255, 254, 3, 0, 0, 3, 0,
		0, 0, 0, 1, 1, 0, 3, 0, 232, 2, 0, 2, 2, 0,
		1, 1, 232, 0, 0, 0, 127, 0, 0, 3, 0, 0, 0, 0)
	raw = append(raw, "patt"...)
	raw = append(raw, 74, 0x21, 48, 32)
	raw = append(raw, "patt"...)
	raw = append(raw, 98, 1, 0, 2, 0, 0x60, 2, 1, 0, 0, 0, 1, 0, 0x60, 0, 28)
	raw = append(raw, "patt"...)
	raw = append(raw, 100, 2, 0, 32)
	raw = append(raw, "patt"...)
	raw = append(raw, 122, 3, 0, 31, 0, 0x40, 3, 1)
	raw = append(raw, "patt"...)
	for slot, wave := range []byte{1, 0, 26} {
		raw = append(raw, "inst"...)
		raw = append(raw, 0xc0, wave, 0, 0)
		switch slot {
		case 0:
			raw = append(raw, 0xa0, 64, 64, 4)
		case 1:
			raw = append(raw, 0xa0, 64, 32, 2)
		}

		raw = append(raw, 0xb0, 4, 0, 0)
		raw = append(raw, "insf"...)
		raw = append(raw, 0xd0, 0, 0, 1)
		if slot == 1 {
			raw = append(raw, 0xd0, 24, 0, 2)
		}

		if slot != 2 {
			raw = append(raw, 0xe0, 0, 0, 0)
		}
	}

	raw = append(raw, "inst"...)
	raw = append(raw, make([]byte, 1152-len(raw))...)
	copy(raw[320:], bytes.Repeat([]byte{128}, 128))
	copy(raw[1024:], bytes.Repeat([]byte{64}, 128))
	return raw
}

func TestPumaSequence(t *testing.T) {
	raw := pumaFixture()
	if !LooksLikePuma(raw[:1084]) || LooksLikePuma(raw[:79]) {
		t.Fatal("incorrect Puma probe")
	}

	loaded, err := Puma(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	if data.Name != "Puma" || !data.IsAmiga() || !data.IsMOD() || data.NumChannels != 4 || len(data.Patterns) != 3 || len(data.OrderList) != 3 {
		t.Fatalf("wrong Puma sequence: %v", data.OrderList)
	}

	for order, pattern := range data.Patterns {
		if int(data.OrderList[order]) != order || len(pattern) != 32 {
			t.Fatalf("wrong layout at order %d", order)
		}
	}

	first := data.Patterns[0][0].(futureRow)
	for lane, expected := range [][2]byte{{0x40, 2}, {0x31, 1}, {0x40, 2}, {0x50, 27}} {
		cell := first.Row[lane]
		if byte(cell.Note) != expected[0] || cell.Instrument != expected[1] {
			t.Fatalf("wrong Puma note or waveform at lane %d: %+v",
				lane,
				cell)
		}
	}

	if first.Row[1].MODEffect != 0xc30 || first.Row[1].Volume != 48 || len(first.ticks) != 3 || first.ticks[2][1].volume != 32 || first.ticks[1][1].pitch != 1616 {
		t.Fatalf("wrong Puma volume or pitch program: %+v", first.ticks)
	}

	for number, effect := range []uint16{0, 0, 0x102, 0x102, 0} {
		if got := data.Patterns[0][number].(futureRow).Row[0].MODEffect; got != effect {
			t.Fatalf("Puma slide at row %d = %03x, want %03x",
				number,
				got,
				effect)
		}
	}

	second := data.Patterns[1][0].(futureRow)
	third := data.Patterns[2][0].(futureRow)
	if data.Patterns[0][31].(futureRow).Row[3].MODEffect != 0x203 || second.Row[2].Note != 0x40 || third.Row[0].Note != 0x30 || third.Row[0].Instrument != 1 || len(second.ticks) != 2 || len(third.ticks) != 2 {
		t.Fatal("incorrect Puma last row, repeated track or inherited speed")
	}

	for slot, value := range []float32{0.5, -1} {
		pcm := data.Instruments[slot].Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
		frame, err := pcm.Sample.Read()
		if err != nil || pcm.Sample.Length() != 128 || float32(frame.Get(0)) != value {
			t.Fatalf("incorrect Puma absolute sample address at slot %d", slot)
		}
	}

	for slot := 10; slot < 52; slot++ {
		pcm := data.Instruments[slot].Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
		if pos, wrapped := pcm.SustainLoop.CalcPos(32, 32); !wrapped || pos != 0 || pcm.Sample.Length() != 32 {
			t.Fatalf("incorrect Puma built-in waveform %d", slot)
		}
	}

	amfPlayRow(t, data, 3)
}

func TestPumaPlayback(t *testing.T) {
	loaded, err := Puma(bytes.NewReader(pumaFixture()), nil)
	if err != nil {
		t.Fatal(err)
	}

	var user settings.UserSettings
	user.Reset()
	player, err := machine.NewMachine(loaded, user)
	if err != nil && err.Error() == "could not identify machine type from song parameters" {
		machine.RegisterMachine(s3mSettings.GetMachineSettings(false))
		player, err = machine.NewMachine(loaded, user)
	}

	if err != nil {
		t.Fatal(err)
	}

	out := sampler.NewSampler(48000, 2, 1, nil)
	out.Stereo = &mixing.StereoMixer{}
	transitions := map[int]int{0: 0, 96: 1, 160: 2}
	for tick := range 161 {
		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		if order, ok := transitions[tick]; ok {
			position := player.(futureMachine).GetPosition()
			if int(position.Order) != order || position.Row != 0 || position.Tick != 0 || len(out.Stereo.Frames) != 960 {
				t.Fatalf("wrong Puma transition at tick %d: %+v",
					tick,
					position)
			}
		}
	}
}

func TestPumaWaveSweep(t *testing.T) {
	raw := pumaFixture()
	raw[240], raw[241] = 1, 2
	copy(raw[194:], []byte{0xa0, 4, 252, 2})
	loaded, err := Puma(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	pattern := loaded.(*layout.Song).Patterns[0]
	for tick, sample := range []byte{27, 28, 29, 28, 27} {
		row := pattern[tick].(futureRow)
		if len(row.ticks) != 1 || row.ticks[0][3].sample != sample || row.ticks[0][3].swap != (tick != 0) {
			t.Fatalf("incorrect Puma waveform sweep at tick %d", tick)
		}
	}

	if pattern[0].(futureRow).ticks[0][0].pitch != 1728 || pattern[1].(futureRow).ticks[0][0].pitch != 1712 {
		t.Fatal("incorrect Puma signed pitch ramp")
	}

	const sweepTicks = 5
	sweep := dsmRender(t, loaded, sweepTicks)
	for _, event := range pattern[1:sweepTicks] {
		event.(futureRow).Row[3].Instrument = 0
	}

	steady := dsmRender(t, loaded, sweepTicks)
	firstTick := len(sweep) / sweepTicks
	if !slices.Equal(sweep[:firstTick], steady[:firstTick]) || slices.Equal(sweep, steady) {
		t.Fatal("Puma waveform changes must affect playback after the initial attack")
	}
}

func TestPumaLongPlaylist(t *testing.T) {
	const orders = 73
	fixture := pumaFixture()
	raw := make([]byte, 80+orders*14)
	copy(raw, fixture[:20])
	raw[13] = orders - 1
	raw = append(raw, fixture[122:258]...)
	if !LooksLikePuma(raw[:1084]) {
		t.Fatal("expected a valid probe with patt outside the prefix")
	}

	if _, err := Puma(bytes.NewReader(raw), nil); err != nil {
		t.Fatal(err)
	}

	raw[80+orders*14-1] = 1
	if _, err := Puma(bytes.NewReader(raw), nil); err == nil {
		t.Fatal("accepted an invalid order after the probe window")
	}
}

func TestPumaRejectsLookalikes(t *testing.T) {
	raw := pumaFixture()
	for offset, value := range map[int]byte{
		0: 31, 12: 1, 15: 0, 17: 33, 19: 1, 20: 1, 22: 0, 26: 0,
		80: 128, 82: 1, 85: 50, 92: 16, 93: 1, 122: 'P',
	} {
		bad := bytes.Clone(raw)
		bad[offset] = value
		if LooksLikePuma(bad[:1084]) {
			t.Errorf("accepted Puma lookalike at byte %d", offset)
		}

		if _, err := Puma(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("decoded invalid Puma header at byte %d", offset)
		}
	}

	for offset, value := range map[int]byte{
		126: 75, 129: 0, 137: 33, 149: 29, 170: 0, 174: 0, 178: 0xa0, 179: 52,
		182: 0xd0, 187: 3, 190: 0, 194: 0xc0, 195: 1, 215: 252, 254: 0,
	} {
		bad := bytes.Clone(raw)
		bad[offset] = value
		if _, err := Puma(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("accepted invalid Puma track or program at byte %d", offset)
		}
	}

	for _, offset := range []uint32{232, 1026, 1 << 20} {
		bad := bytes.Clone(raw)
		binary.BigEndian.PutUint32(bad[20:], offset)
		if _, err := Puma(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("accepted invalid absolute sample address %d", offset)
		}
	}

	for _, size := range []int{79, 121, 128, 253, 257, len(raw) - 1} {
		if _, err := Puma(bytes.NewReader(raw[:size]), nil); err == nil {
			t.Errorf("accepted truncated Puma of %d bytes", size)
		}
	}
}
