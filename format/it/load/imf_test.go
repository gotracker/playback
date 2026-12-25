package load

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
)

func imfTestHeader() []byte {
	data := make([]byte, 576+256)
	copy(data, "Orpheus")
	data[32], data[34], data[36] = 2, 1, 1
	data[48], data[49], data[50], data[51] = 2, 125, 64, 64
	copy(data[60:], "IM10")
	for lane := range 32 {
		data[64+16*lane+15] = 2
	}

	data[79], data[111], data[110] = 0, 1, 255
	data[577] = 0xff
	return data
}

func TestIMFHeader(t *testing.T) {
	var header imfHeader
	channels, err := header.read(bytes.NewReader(imfTestHeader()))
	if err != nil || channels != 3 || header.Channels[2].Pan != 255 || header.Channels[1].Status != imfDisabled {
		t.Fatalf("IMF layout: %d channels, error %v",
			channels,
			err)
	}

	for offset, invalid := range map[int]byte{60: 0, 33: 2, 49: 31, 51: 128, 575: 3, 576: 1} {
		data := imfTestHeader()
		data[offset] = invalid
		if _, err := header.read(bytes.NewReader(data)); err == nil {
			t.Fatalf("accepted invalid byte at %d", offset)
		}
	}
}

func TestIMFPattern(t *testing.T) {
	var header imfHeader
	channels, err := header.read(bytes.NewReader(imfTestHeader()))
	if err != nil {
		t.Fatal(err)
	}

	packed := []byte{19, 0, 2, 0, 0xe0, 0x40, 1, 0x0c, 48, 0x21, 0xa0, 0x41, 1, 8, 0x82, 2, 150, 0, 0}
	budget := imfMT2MaxCells
	pattern, err := header.pattern(&amsReader{data: packed}, channels, &budget)
	if err != nil {
		t.Fatal(err)
	}

	row := pattern[0].(layout.Row[period.Hertz])
	if row[0].Note != 60 || row[0].VolPan != 48 || row[0].Effect.ToRune() != 'S' || row[0].EffectParameter != 0xb0 || row[1].HasCommand() || row[2].Effect.ToRune() != 'T' || row[2].EffectParameter != 150 {
		t.Fatalf("incorrect IMF events: %v", row)
	}

	packed[0]--
	if _, err := header.pattern(&amsReader{data: packed}, channels, &budget); err == nil {
		t.Fatal("pattern read past its declared length")
	}

	packed = []byte{10, 0, 1, 0, 0xc0, 0x0a, 192, 0x0c, 36, 0}
	pattern, err = header.pattern(&amsReader{data: packed}, channels, &budget)
	if err != nil {
		t.Fatal(err)
	}

	cell := pattern[0].(layout.Row[period.Hertz])[0]
	if !cell.HasVolume() || cell.VolPan != 36 || cell.Effect.ToRune() != 'X' || cell.EffectParameter != 192 {
		t.Fatal("pan before volume must preserve both columns")
	}
}

func imfTestModule() []byte {
	data := imfTestHeader()
	data[78] = 128
	packed := []byte{
		0xe0, 0x40, 1, 0x0c, 48, 0x21, 0xa0, 0xe2, 0x41, 1, 1, 1, 2, 150, 0xc1, 1, 9, 2, 100, 0,
		0xe0, 0x41, 1, 0x21, 0xa1, 0x0c, 32, 0,
		0x20, 0xa0, 0, 0,
		0x20, 0x40, 1, 0, 0, 0, 0,
	}
	data = binary.LittleEndian.AppendUint16(data, uint16(len(packed)+4))
	data = binary.LittleEndian.AppendUint16(data, 7)
	data = append(data, packed...)
	inst := make([]byte, 384)
	copy(inst, "Split")
	inst[32+49], inst[378] = 1, 2
	copy(inst[380:], "II10")
	for kind, level := range []byte{64, 128, 0} {
		points := inst[160+64*kind:]
		points[2], points[4], points[6] = level, 1, level
		copy(inst[352+8*kind:], []byte{2, 1, 0, 1, 1})
	}

	inst[166], inst[356], inst[364], inst[376] = 32, 3, 5, 128
	data = append(data, inst...)
	for slot, wave := range [][]byte{{64, 64, 64, 64}, {0, 192, 0, 192, 0, 192, 0, 192}} {
		header := make([]byte, 64)
		header[16], header[24], header[32] = byte(len(wave)), byte(len(wave)), 64
		binary.LittleEndian.PutUint32(header[28:], 12000)
		header[48] = 1 | byte(slot<<2)
		copy(header[60:], "IS10")
		data = append(data, header...)
		data = append(data, wave...)
	}

	return data
}

func TestIMFSecondaryVolume(t *testing.T) {
	data, err := IMF(bytes.NewReader(imfTestModule()), nil)
	if err != nil {
		t.Fatal(err)
	}

	loaded := data.(*layout.Song[period.Hertz])
	row := loaded.Patterns[0][0].(*imfRow)
	row.Row[0].What |= itfile.ChannelDataFlagVolPan
	row.Row[0].VolPan = 79
	row.Row[0].Effect, row.Row[0].EffectParameter = 'A'-'@', 2
	row.Row[2].What = 0
	row.second[2] = mdlEffect{}
	row.second[0] = mdlEffect{'T', 150}
	paired := renderMDLDBM(t, loaded, 1)
	row.second[0] = mdlEffect{}
	row.Row[0].Effect, row.Row[0].EffectParameter = 'T'-'@', 150
	single := renderMDLDBM(t, loaded, 1)
	row.Row[0].What &^= itfile.ChannelDataFlagVolPan
	withoutSlide := renderMDLDBM(t, loaded, 1)
	if len(paired) != 800 || !slices.Equal(paired, single) || slices.Equal(paired, withoutSlide) {
		t.Fatal("paired IMF effects must execute tempo and exactly one fine volume slide")
	}
}

func TestIMFPlayback(t *testing.T) {
	data, err := IMF(bytes.NewReader(imfTestModule()), nil)
	if err != nil {
		t.Fatal(err)
	}

	loaded := data.(*layout.Song[period.Hertz])
	channels := loaded.ChannelSettings
	if loaded.Name != "Orpheus" || loaded.OrderList[1] != index.NextPattern || len(channels) != 3 || channels[0].Muted || channels[1].Enabled || !channels[2].Enabled || !channels[2].Muted || channels[2].InitialPanning != 256 {
		t.Fatal("incorrect channel or order settings")
	}

	low, _ := loaded.GetInstrument(1, 60)
	high, _ := loaded.GetInstrument(1, 61)
	if low == nil || high == nil || low == high || !loaded.IsUnmappedKey(1, 11) {
		t.Fatal("invalid instrument keyboard")
	}

	for _, inst := range loaded.Instruments {
		voice := inst.Inst.(*amsPCM)
		begin, end, enabled := voice.PlaybackBounds()
		if !enabled || begin != 0 || end != 4 || inst.Static.Name != "Split" || !voice.VolEnv.Enabled || !voice.VolEnv.Sustain.Enabled() || voice.VolEnv.Values[1].Y != 32 || !voice.PanEnv.Loop.Enabled() || voice.PanEnv.Values[0].Y != 128 || !voice.PitchFiltMode || voice.PitchFiltEnv.Values[0].Y != 31 {
			t.Fatal("incorrect IMF loop or envelope settings")
		}
	}

	const frames = 800
	audio := renderMDLDBM(t, loaded, 8)
	if len(audio) != 8*frames {
		t.Fatalf("muted channel speed/BPM: got %d frames", len(audio))
	}

	for tick, positive := range map[int]bool{0: true, 1: false, 2: true, 3: false, 5: true, 6: true} {
		value := audio[tick*frames+600][0]
		if value == 0 || (value > 0) != positive {
			t.Fatalf("unexpected mapped PCM at tick %d: %v",
				tick,
				value)
		}
	}

	if audio[6*frames+600][0] >= audio[5*frames+600][0] {
		t.Fatal("volume envelope did not attenuate the held note")
	}
}

func TestIMFTruncated(t *testing.T) {
	data := imfTestModule()
	for _, length := range []int{60, 831, 835, 840, len(data) - 80, len(data) - 1} {
		if _, err := IMF(bytes.NewReader(data[:length]), nil); err == nil {
			t.Fatalf("accepted %d bytes", length)
		}
	}

	for _, offset := range []int{835, len(data) - 72 + 19, bytes.Index(data, []byte("II10")) - 1} {
		old := data[offset]
		data[offset] = 255
		if _, err := IMF(bytes.NewReader(data), nil); err == nil {
			t.Fatalf("accepted bad size at %d", offset)
		}

		data[offset] = old
	}
}
