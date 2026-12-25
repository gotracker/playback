package load

import (
	"bytes"
	"testing"

	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/period"
)

func medTestBlock(data []byte, base, number, tracks, rows int, events ...byte) []byte {
	table := medOffset(data[base+16:])
	medTestOffset(data, table+number*4, len(data))
	if data[base+3] == '0' {
		data = append(data, byte(tracks), byte(rows-1))
	} else {
		header := make([]byte, 8)
		medTestWord(header, 0, tracks)
		medTestWord(header, 2, rows-1)
		data = append(data, header...)
	}

	return append(data, events...)
}

func TestMEDBlocks(t *testing.T) {
	for version := range byte(4) {
		data := medTestSong(nil, version, "Block")
		if version >= 2 {
			data = medTestSections(data, 0, []int{0})
		}

		if version == 0 {
			data = medTestBlock(data, 0, 0, 1, 2, 0xcd, 0x1c, 0x32, 0, 15, 255)
		} else {
			data = medTestBlock(data, 0, 0, 1, 2, 13, 0xf1, 12, 0x32, 0x80, 0, 0, 0)
		}

		_, module, err := readMED(bytes.NewReader(data), nil)
		if err != nil {
			t.Fatal(err)
		}

		orders, err := module.orders()
		if err != nil {
			t.Fatal(err)
		}

		patterns, channels, err := module.patterns(&orders)
		if err != nil || channels != 4 {
			t.Fatalf("MMD%d layout: %v",
				version,
				err)
		}

		first := patterns[0][0].(layout.Row[period.Hertz])[0]
		cut := patterns[0][1].(layout.Row[period.Hertz])[0]
		want := 60
		if version == 3 {
			want = 36
		}

		if int(first.Note) != want || first.Instrument != 49 || first.VolPan != 32 || !cut.HasNote() || cut.Note != 254 {
			t.Errorf("MMD%d: unexpected cells %v, %v",
				version,
				first,
				cut)
		}
	}
}

func TestMEDCommandPage(t *testing.T) {
	data := medTestSong(nil, 3, "Commands")
	data[556+263] = 0x10
	data = medTestSections(data, 0, []int{0})
	block := len(data)
	data = medTestBlock(data, 0, 0, 1, 3, 37, 1, 12, 63, 0, 0, 9, 1, 0x80, 0, 0, 0)
	info := len(data)
	medTestOffset(data, block+4, info)
	data = append(data, make([]byte, 36)...)
	medTestOffset(data, info+12, len(data))
	data = append(data, 0, 1, 0, 0, 0, 0, 0, 0)
	medTestOffset(data, info+40, len(data))
	data = append(data, 15, 132, 0, 0, 0, 0)
	medTestOffset(data, info+16, len(data))
	data = append(data, make([]byte, 10)...)
	medTestOffset(data, len(data)-10, len(data)-6)
	data = medTestBank(data, 0, bytes.Repeat([]byte{64}, 16))
	loaded, err := MED(bytes.NewReader(data), nil)
	if err != nil {
		t.Fatal(err)
	}

	rows := loaded.(*layout.Song[period.Hertz]).Patterns[0]
	first, next := rows[0].(layout.Row[period.Hertz]), rows[1].(layout.Row[period.Hertz])
	if first[0].VolPan != 32 || next[0].Effect != 1 || next[0].EffectParameter != 1 {
		t.Fatalf("volume or speed collision: %v, %v",
			first,
			next)
	}

	audio := medRender(t, loaded, 4)
	if len(audio[0]) != 240 || audio[2][200][0] <= 0 || audio[3][200][0] >= 1.0/32768 {
		t.Fatal("500 BPM page effect or next-row speed did not reach playback")
	}
}
