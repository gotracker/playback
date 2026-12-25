package load

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/player/feature"
)

func musTestSong(music []byte) []byte {
	header := make([]byte, 1100)
	copy(header, "First")
	copy(header[32:], "wave")
	header[65], header[1088] = 64, 1
	binary.LittleEndian.PutUint32(header[1096:], uint32(len(music)))
	return append(header, music...)
}

func musChunk(tag string, payload []byte) []byte {
	header := binary.LittleEndian.AppendUint32([]byte(tag), uint32(len(payload)+8))
	return append(header, payload...)
}

func musFixture() []byte {
	first := musTestSong([]byte{13, 1, 18, 6, 0xc0, 25, 0x81})
	first[1092] = 5
	second := musTestSong([]byte{13, 2, 18, 6, 0x81})
	copy(second, "Other")
	copy(second[66:], second[32:66])
	second[98], second[99] = 8, 32
	copy(second[100:], second[66:100])
	sample := make([]byte, 40)
	copy(sample, "wave")
	sample[32], sample[36] = 1, 17
	sample = append(sample, 0)
	sample = append(sample, bytes.Repeat([]byte{80}, 8)...)
	sample = append(sample, bytes.Repeat([]byte{176}, 8)...)
	raw := append(musChunk("SONG", first), musChunk("SMPL", sample)...)
	return append(raw, musChunk("SONG", second)...)
}

func TestKarlMortonSequences(t *testing.T) {
	raw := musFixture()
	var energy [2]float64
	var cycles [2]int
	for number := range 2 {
		var options []feature.Feature
		if number != 0 {
			options = append(options, feature.Sequence{Index: number})
		}

		loaded, err := KarlMorton(bytes.NewBuffer(raw), options)
		if err != nil {
			t.Fatal(err)
		}

		data := loaded.(*layout.Song)
		if data.Name != [2]string{"First", "Other"}[number] || data.NumChannels != 4 || len(data.Instruments) != 2 {
			t.Fatalf("wrong sequence or duplicate sample bank for song %d", number)
		}

		inst := data.Instruments[number]
		pcm := inst.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
		if pos, wrapped := pcm.SustainLoop.CalcPos(17, 17); !wrapped || pos != 1 || inst.Static.Name != "wave" || int(inst.SampleRate) != [2]int{8363, 7895}[number] || int(inst.Static.Volume) != 64>>number {
			t.Fatalf("wrong loop or sample defaults for song %d", number)
		}

		for row := range 3 {
			cell := data.Patterns[0][row].(layout.Row)[0]
			if cell.Note != 0x40 || int(cell.Instrument) != number+1 || cell.MODPeriod != 428 || cell.MODEffect != 0xf06 {
				t.Fatalf("wrong mapped cell: %+v", cell)
			}
		}

		if number == 0 {
			last := data.Patterns[1][2].(layout.Row)
			if len(data.OrderList) != 2 || data.RestartOrder != 1 || last[0].Note != 0x50 || last[0].MODEffect != 0xf06 || last[1].Command != 'C'-'@' || last[1].Info != 2 {
				t.Fatal("lost cross-pattern repeat, command recall or restart row")
			}
		}

		frames := dsmRender(t, data, 6)
		for frame, pair := range frames {
			energy[number] += float64(pair[0]*pair[0] + pair[1]*pair[1])
			if frame > 0 && frames[frame-1][0] <= 0 && pair[0] > 0 {
				cycles[number]++
			}
		}
	}

	if energy[0] < 3*energy[1] || energy[0] > 5*energy[1] || cycles[0] <= cycles[1] {
		t.Fatalf("expected quieter, flatter second song, energies %v cycles %v",
			energy,
			cycles)
	}
}

func TestKarlMortonRejectsLookalikes(t *testing.T) {
	raw := musFixture()
	for _, magic := range []string{"MUS\x1a", "MThd", "RIFF", "SMPL"} {
		bad := bytes.Clone(raw)
		copy(bad, magic)
		if _, err := KarlMorton(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("accepted unrelated MUS signature %q", magic)
		}
	}

	for _, choice := range []int{-1, 2} {
		if _, err := KarlMorton(bytes.NewReader(raw), []feature.Feature{feature.Sequence{Index: choice}}); err == nil {
			t.Errorf("accepted missing sequence %d", choice)
		}
	}

	sample := bytes.Index(raw, []byte("SMPL"))
	for _, end := range []int{7, 1107, sample, sample + 47, len(raw) - 1} {
		if _, err := KarlMorton(bytes.NewReader(raw[:end]), nil); err == nil {
			t.Errorf("accepted truncated file at %d", end)
		}
	}

	for _, music := range [][]byte{{13}, {13, 1, 0}, bytes.Repeat([]byte{255}, 128)} {
		bad := append(musChunk("SONG", musTestSong(music)), raw[sample:]...)
		if _, err := KarlMorton(bytes.NewReader(bad), nil); err == nil {
			t.Fatal("accepted broken or overlong music stream")
		}
	}
}

func TestKarlMortonHeader(t *testing.T) {
	chunk := musTestSong([]byte{13, 1, 18, 3})
	if !musValidSong(chunk) {
		t.Fatal("rejected valid song header")
	}

	for offset, value := range map[int]byte{0: 1, 7: 65, 63: 32, 64: 16, 65: 65, 1086: 1, 1088: 5, 1096: 5} {
		bad := bytes.Clone(chunk)
		bad[offset] = value
		if musValidSong(bad) {
			t.Errorf("accepted malformed song field at %d", offset)
		}
	}
}
