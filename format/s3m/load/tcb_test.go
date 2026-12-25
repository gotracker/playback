package load

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/mixing"
)

func tcbControl() ([]byte, []byte) {
	const patternStart = 306
	raw := make([]byte, patternStart+512+196)
	copy(raw, "AN COOL.")
	raw[11], raw[12], raw[142], raw[145] = 1, 10, 1, 1
	copy(raw[146:], "wave    ")
	copy(raw[patternStart:], []byte{0x10, 0x00, 0x20, 0x10, 0x27, 0x20, 0x3b, 0xf0})
	bank := raw[patternStart+512:]
	control := make([]byte, 1084+1024)
	control[950] = 1
	copy(control[1080:], "M.K.")
	copy(control[1084:], []byte{0x03, 0x58, 0x10, 0, 0x01, 0xac, 0x20, 0, 0x01, 0x1d, 0x30, 0, 0x10, 0x71, 0, 0})
	for lane, slot := range []int{0, 1, 2, 15} {
		level := byte(48 - 8*lane)
		copy(bank[4+4*slot:], []byte{level * 2, 0, 0, 8})
		binary.BigEndian.PutUint32(bank[68+8*slot:], uint32(196+12*lane))
		binary.BigEndian.PutUint32(bank[72+8*slot:], 12)
		copy(control[20+30*slot+22:], []byte{0, 6, 0, level, 0, 2, 0, 4})
	}

	for lane := range 4 {
		for _, value := range []byte{1, 2, 3, 4, 80, 64, 32, 16, 176, 192, 224, 240} {
			signed := value >> lane
			raw = append(raw, signed^0x80)
			control = append(control, signed)
		}
	}

	return raw, control
}

func TestTCBProTrackerControl(t *testing.T) {
	raw, control := tcbControl()
	if _, err := TCB(bytes.NewReader(control), nil); err == nil {
		t.Fatal("accepted ordinary ProTracker module as TCB")
	}

	loaded, err := TCB(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	mod, err := MOD(bytes.NewReader(control), nil)
	if err != nil {
		t.Fatal(err)
	}

	data, want := loaded.(*layout.Song), mod.(*layout.Song)
	if data.NumChannels != 4 || data.InitialTempo != 6 || data.InitialBPM != 125 || len(data.Instruments) != 16 || data.Instruments[0].Static.Name != "wave" {
		t.Fatal("incorrect TCB channels, speed or sample bank")
	}

	row, reference := data.Patterns[0][0].(layout.Row), want.Patterns[0][0].(layout.Row)
	for lane, cell := range reference {
		if row[lane].Note != cell.Note || row[lane].MODPeriod != cell.MODPeriod || row[lane].Instrument != cell.Instrument || data.ChannelSettings[lane].InitialPanning != want.ChannelSettings[lane].InitialPanning {
			t.Fatalf("TCB lane %d differs from MOD: %+v vs %+v",
				lane,
				row[lane],
				cell)
		}
	}

	if !slices.Equal(dsmRender(t, data, 7), dsmRender(t, want, 7)) {
		t.Fatal("TCB and ProTracker playback differ")
	}
}

func TestTCBAtariOrders(t *testing.T) {
	raw, control := tcbControl()
	raw[11], raw[14], raw[142], raw[145] = 2, 1, 2, 0
	raw[312] = 0x30
	raw = slices.Insert(raw, 306, make([]byte, 512)...)
	for _, slot := range []int{0, 1, 2, 15} {
		control[20+slot*30+24] = 5
	}

	copy(control[1084:], []byte{0x02, 0xd0, 0x10, 0, 0x01, 0x68, 0x20, 0, 0, 0xf0, 0x30, 0, 0x10, 0xb4, 0, 0})
	loaded, err := TCB(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	if data.Amiga || len(data.OrderList) != 2 || data.OrderList[0] != 1 || data.OrderList[1] != 0 || len(data.Patterns) != 2 {
		t.Fatal("incorrect Atari frequency flag or pattern order")
	}

	want, err := MOD(bytes.NewReader(control), nil)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(dsmRender(t, data, 7), dsmRender(t, want, 7)) {
		t.Fatal("Atari TCB playback differs from transposed, finetuned ProTracker control")
	}
}

func TestTCBBeta(t *testing.T) {
	raw, _ := tcbControl()
	beta := append([]byte(nil), raw[:144]...)
	beta = append(beta, raw[146:274]...)
	beta = append(beta, raw[306:]...)
	beta[7], beta[12], beta[142] = '!', 13, 0
	loaded, err := TCB(bytes.NewBuffer(beta), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	row := data.Patterns[0][0].(layout.Row)
	if data.Amiga || len(data.OrderList) != 1 || data.Instruments[0].SampleRate != 8651 || data.Instruments[0].Static.Name != "wave" || row[0].Note != 0x33 || row[3].Note != 0x62 {
		t.Fatal("wrong beta bank, orders, or Atari tuning")
	}

	amfPlayRow(t, data, 3)
}

func TestTCBEffects(t *testing.T) {
	raw, _ := tcbControl()
	raw[12] = 15
	copy(raw[276:], []byte{0, 80, 0x80, 0})
	raw[297] = 2
	copy(raw[306:], []byte{0x20, 1, 0, 2, 0, 0, 0, 0, 0, 0x0b})
	raw[323], raw[329] = 0x0c, 0x0d
	loaded, err := TCB(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	row := data.Patterns[0][0].(layout.Row)
	if row[0].MODEffect != 0x203 || row[1].MODEffect != 0x1ff || data.Patterns[0][2].(layout.Row)[3].MODEffect != 0xd00 {
		t.Fatal("incorrect TCB pitch bend or pattern break")
	}

	frames := dsmRender(t, data, 3)
	quiet := func(frame mixing.StereoFrame) bool { return frame == (mixing.StereoFrame{}) }
	if !quiet(frames[len(frames)/2]) || quiet(frames[len(frames)*5/6]) {
		t.Fatal("TCB sample interrupt or continue failed")
	}
}

func TestTCBRejectsMalformed(t *testing.T) {
	raw, _ := tcbControl()
	for _, end := range []int{143, 145, 273, 305, 817, 1013, len(raw) - 1} {
		if _, err := TCB(bytes.NewReader(raw[:end]), nil); err == nil {
			t.Fatalf("accepted TCB truncated at %d", end)
		}
	}

	for offset, value := range map[int]byte{7: '?', 8: 1, 11: 0, 12: 16, 13: 1, 14: 1, 141: 128, 142: 128, 143: 1, 145: 2, 306: 0x0f, 816: 0x3c} {
		bad := bytes.Clone(raw)
		bad[offset] = value
		if _, err := TCB(bytes.NewReader(bad), nil); err == nil {
			t.Fatalf("accepted malformed TCB at %d", offset)
		}
	}
}

func TestTCBSampleOffsets(t *testing.T) {
	bank := make([]byte, 206)
	copy(bank[4:], []byte{127, 0, 0, 3, 80})
	copy(bank[68:], []byte{0, 0, 0, 200, 0, 0, 0, 6, 0, 0, 0, 196, 0, 0, 0, 4})
	copy(bank[196:], []byte{64, 128, 192, 255, 4, 8, 16, 32, 64, 128})
	var names [16][8]byte
	copy(names[0][:], "lead    ")
	samples, err := tcbSamples(bytes.NewReader(bank), names, 8363)
	if err != nil {
		t.Fatal(err)
	}

	if len(samples) != 16 || !bytes.Equal(samples[0].Sample, bank[200:]) || !bytes.Equal(samples[1].Sample, bank[196:200]) {
		t.Fatal("wrong TCB sample locations")
	}

	header := samples[0].Ancillary.(*s3mfile.SCRSDigiplayerHeader)
	if header.Volume != 64 || header.LoopBegin.Lo != 3 || header.LoopEnd.Lo != 6 || string(header.SampleName[:5]) != "lead\x00" {
		t.Fatalf("wrong TCB sample header: %+v", header)
	}

	if _, err := tcbSamples(bytes.NewReader(bank[:205]), names, 8363); err == nil {
		t.Fatal("accepted truncated TCB sample")
	}

	binary.BigEndian.PutUint32(bank[68:], 0xfffffffe)
	if _, err := tcbSamples(bytes.NewReader(bank), names, 8363); err == nil {
		t.Fatal("accepted overflowing TCB offset")
	}
}
