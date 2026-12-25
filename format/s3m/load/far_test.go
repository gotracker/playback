package load

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/voice/loop"
)

func farFixture() []byte {
	const patternOffset = 98 + 3 + 771 + 2
	raw := make([]byte, patternOffset+2+4*64+2+64)
	copy(raw, "FAR\xfeFar test")
	copy(raw[44:], "\r\n\x1a")
	binary.LittleEndian.PutUint16(raw[47:], patternOffset)
	raw[49], raw[65], raw[75], raw[91], raw[96] = 0x10, 1, 6, 15, 3
	directory := raw[101:]
	directory[1], directory[256], directory[257], directory[258] = 2, 1, 2, 1
	binary.LittleEndian.PutUint16(directory[259:], 2+4*64)
	directory[263] = 2 + 64
	pattern := raw[patternOffset:]
	pattern[0], pattern[1] = 1, 9
	copy(pattern[2+15*4:], []byte{25, 63, 16, 0xf3})
	pattern[2+64+3] = 0xf5
	raw = append(raw, 1, 0, 0, 0, 0, 0, 0, 128)
	first := make([]byte, 48)
	first[32], first[37] = 1, 8
	raw = append(raw, first...)
	raw = append(raw, 32)
	last := make([]byte, 48)
	copy(last, "last")
	last[32], last[37], last[38], last[42], last[46], last[47] = 8, 16, 2, 8, 1, 8
	raw = append(raw, last...)
	return append(raw, 0, 32, 0, 64, 0, 64, 0, 192)
}

func TestFAR(t *testing.T) {
	raw := farFixture()
	loaded, err := FAR(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	if data.Name != "Far test" || data.NumChannels != 16 || data.InitialTempo != 6 || data.InitialBPM != 80 || data.RestartOrder != 1 || len(data.Patterns) != 3 || len(data.Patterns[0]) != 4 || len(data.Patterns[2]) != 1 {
		t.Fatal("incorrect FAR header, pattern sizes or sparse pattern numbering")
	}

	if !data.ChannelSettings[0].Muted || data.ChannelSettings[15].Muted || data.ChannelSettings[15].InitialPanning != panning.FromMOD(248) {
		t.Fatal("incorrect FAR channel state")
	}

	pattern := data.Patterns[0]
	cell := pattern[0].(layout.Row)[15]
	if cell.Note != 0x40 || cell.Instrument != 64 || cell.Volume != 64 || cell.Command != 'A'-'@' || cell.Info != 3 || pattern[1].(layout.Row)[0].Info != 5 || pattern[2].(layout.Row)[0].Command != 'C'-'@' {
		t.Fatal("incorrect FAR note, speed change or break row")
	}

	if len(data.Instruments) != 64 || data.Instruments[0].Static.Volume != 32 || data.Instruments[63].Static.Name != "last" || data.Instruments[63].SampleRate != 16726 {
		t.Fatal("FAR sample bitmap or rate")
	}

	pcm := data.Instruments[63].Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
	repeat, ok := pcm.SustainLoop.(*loop.Normal)
	if !ok || repeat.Begin != 1 || repeat.End != 4 || pcm.Sample.Length() != 4 {
		t.Fatal("FAR 16-bit byte lengths were not converted to frames")
	}

	if frames := amfPlayRow(t, data, 3); frames != 4500 {
		t.Fatalf("FAR row rendered %d frames", frames)
	}

	for _, size := range []int{97, 871, len(raw) - 59, len(raw) - 1} {
		if _, err := FAR(bytes.NewReader(raw[:size]), nil); err == nil {
			t.Errorf("accepted truncated FAR at %d", size)
		}
	}

	raw[101+259]++
	if _, err := FAR(bytes.NewReader(raw), nil); err == nil {
		t.Fatal("accepted partial FAR row")
	}

	binary.LittleEndian.PutUint16(raw[101+259:], 2+257*64)
	raw = append(raw, make([]byte, 253*64)...)
	if _, err := FAR(bytes.NewReader(raw), nil); err == nil {
		t.Fatal("accepted FAR pattern exceeding the player row index")
	}
}
