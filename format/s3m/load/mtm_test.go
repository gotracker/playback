package load

import (
	"bytes"
	"slices"
	"testing"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
)

const (
	mtmTestOrders = 66 + 2*37
	mtmTestTracks = mtmTestOrders + 128
	mtmTestMap    = mtmTestTracks + 2*192
	mtmTestPCM    = mtmTestMap + 2*64 + 40
)

func mtmFixture() []byte {
	raw := make([]byte, mtmTestPCM+12+24)
	copy(raw, "MTM\x10Tracks")
	copy(raw[24:], []byte{2, 0, 1, 2, 40, 0, 2, 0, 3, 4, 0x20, 7, 15, 1})
	for number := range 2 {
		slot := raw[66+number*37:]
		copy(slot, []string{"narrow", "wide"}[number])
		width := byte(number + 1)
		slot[22], slot[26], slot[30] = 12*width, 2*width, 10*width+1
		slot[34], slot[35], slot[36] = byte(number*96), 60, byte(number)
	}

	copy(raw[mtmTestOrders:], []byte{1, 0xfe, 0, 1})
	copy(raw[mtmTestTracks:], []byte{24 << 2, 0x1f, 3, 0, 0x0a, 0x42, 0, 8, 0xff})
	copy(raw[mtmTestTracks+192:], []byte{36 << 2, 0x2c, 48, 0, 0x0e, 0x8c, 0, 0x0f, 150})
	copy(raw[mtmTestMap:], []byte{2, 0, 0, 0, 1, 0, 2, 0})
	copy(raw[mtmTestMap+64:], []byte{1, 0, 0, 0, 0, 0, 0, 0})
	copy(raw[mtmTestMap+128:], "comment is not waveform data")
	copy(raw[mtmTestPCM:], bytes.Repeat([]byte{192}, 12))
	copy(raw[mtmTestPCM+12:], bytes.Repeat([]byte{0, 64}, 12))
	return raw
}

func TestMTM(t *testing.T) {
	loaded, err := MTM(bytes.NewReader(mtmFixture()), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	if data.Name != "Tracks" || data.NumChannels != 4 || len(data.Patterns) != 2 || len(data.Patterns[1]) != 3 || !slices.Equal(data.OrderList, []index.Pattern{1, 254, 0}) {
		t.Fatal("invalid MTM sequence, rows or channel count")
	}

	for lane, want := range []byte{8, 120, 248, 24} {
		if data.ChannelSettings[lane].InitialPanning != panning.FromMOD(want) {
			t.Fatalf("incorrect pan on lane %d", lane)
		}
	}

	row := data.Patterns[0][0].(layout.Row)
	reused := data.Patterns[1][0].(layout.Row)
	if row[0].Note != 0x50 || row[0].Instrument != 2 || row[0].Volume != 48 || row[1].HasNote() || row[2].Note != 0x40 || row[2].Instrument != 1 || row[3].Note != row[0].Note || row[3].Channel() != 3 || reused[0].Note != row[2].Note || reused[0].Channel() != 0 {
		t.Fatalf("incorrect MTM track routing: %+v, %+v",
			row,
			reused)
	}

	next := data.Patterns[0][1].(layout.Row)
	last := data.Patterns[0][2].(layout.Row)
	if next[0].Info != 0x8c || next[2].Info != 0x40 || last[2].HasCommand() || last[0].Info != 150 || last[1].Info != 6 || reused[1].Info != 125 {
		t.Fatal("invalid MTM pan, slide or timing conversion")
	}

	for number, want := range []float32{0.5, -0.5} {
		inst := data.Instruments[number]
		pcm := inst.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
		if pcm.Sample.Length() != 12 || int(inst.SampleRate) != 8363*(number+1) {
			t.Fatalf("incorrect MTM sample width or fine tune on %d", number)
		}

		if pos, wrapped := pcm.SustainLoop.CalcPos(10, 12); !wrapped || pos != 2 {
			t.Fatalf("incorrect MTM loop on %d", number)
		}

		frame, err := pcm.Sample.Read()
		if err != nil || float32(frame.Get(0)) != want {
			t.Fatalf("incorrect unsigned MTM sample %d", number)
		}
	}

	if frames := amfPlayRow(t, data, 3); frames != 3*960 {
		t.Fatalf("MTM F03 duration: %d frames", frames)
	}

	frames := dsmRender(t, data, 1)
	if frames[0][0] <= frames[0][1] || frames[len(frames)-1][0] == 0 {
		t.Fatal("left-panned MTM loop did not sustain across a tick")
	}
}

func TestMTMFullTrack(t *testing.T) {
	raw := mtmFixture()
	raw[32] = 0
	copy(raw[mtmTestTracks+189:], []byte{0, 0x1f, 150})
	copy(raw[mtmTestTracks+192:], []byte{36 << 2, 0x2f, 140})
	loaded, err := MTM(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	if len(data.Patterns[0]) != 64 || data.Patterns[1][63].(layout.Row)[0].Info != 150 || data.Patterns[1][0].(layout.Row)[1].HasCommand() {
		t.Fatal("incorrect 64-row default or simultaneous speed/tempo handling")
	}
}

func TestMTMSingleChannelTiming(t *testing.T) {
	raw := mtmFixture()
	raw[33] = 1
	raw[mtmTestTracks+192+1] = 0x2f
	raw[mtmTestTracks+192+2] = 150
	loaded, err := MTM(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	data.InitialBPM = 150
	if frames := amfPlayRow(t, data, 3); frames != 3*960 {
		t.Fatalf("MTM F03 did not reset the previous tempo: %d frames", frames)
	}
}

func TestMTMRejectInvalid(t *testing.T) {
	raw := mtmFixture()
	for _, end := range []int{0, 65, mtmTestOrders, mtmTestTracks, mtmTestMap - 1, mtmTestPCM - 1, len(raw) - 1} {
		if _, err := MTM(bytes.NewReader(raw[:end]), nil); err == nil {
			t.Errorf("accepted truncated MTM at %d", end)
		}
	}

	for _, offset := range []int{0, 3, 25, 27, 29, 32, 33, 66 + 25, mtmTestOrders, mtmTestMap + 1} {
		bad := slices.Clone(raw)
		bad[offset] = 0xff
		if _, err := MTM(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("accepted invalid MTM field at %d", offset)
		}
	}
}
