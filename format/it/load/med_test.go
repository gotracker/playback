package load

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	itFeature "github.com/gotracker/playback/format/it/feature"
	"github.com/gotracker/playback/player/feature"
)

func medTestWord(data []byte, offset, value int) {
	binary.BigEndian.PutUint16(data[offset:], uint16(value))
}

func medTestOffset(data []byte, offset, value int) {
	binary.BigEndian.PutUint32(data[offset:], uint32(value))
}

func medTestSong(data []byte, version byte, name string) []byte {
	base := len(data)
	prefix := "MMD"
	if base != 0 {
		prefix = "MCN"
	}

	const (
		songOffset = 52
		settings   = songOffset + 63*8
		expansion  = settings + 284
		blocks     = expansion + 80
		title      = blocks + 8
	)

	part := make([]byte, title+len(name))
	copy(part, prefix)
	part[3] = '0' + version
	medTestOffset(part, 8, base+songOffset)
	medTestOffset(part, 16, base+blocks)
	medTestOffset(part, 32, base+expansion)
	medTestOffset(part, expansion+44, base+title)
	medTestOffset(part, expansion+48, len(name))
	copy(part[title:], name)
	medTestWord(part, settings, 1)
	medTestWord(part, settings+2, 1)
	medTestWord(part, settings+260, 33)
	part[settings+265] = 2
	for lane := range 17 {
		part[settings+266+lane] = 64
	}

	return append(data, part...)
}

func TestMEDSongChain(t *testing.T) {
	data := medTestSong(nil, 1, "First")
	data[51] = 1
	medTestOffset(data, 840, len(data))
	data = medTestSong(data, 1, "Second")
	choice := []feature.Feature{itFeature.Sequence{Index: 1}}
	bank, selected, err := readMED(bytes.NewReader(data), choice)
	if err != nil || bank.name != "First" || selected.name != "Second" {
		t.Fatalf("MED titles %q, %q: %v",
			bank.name,
			selected.name,
			err)
	}

	medTestWord(selected.settings, 260, 6)
	bpm, timing := medInitialTempo(selected.settings)
	if bpm != 122 || timing.Fraction != 3067 {
		t.Fatalf("unexpected PAL timing %d %+v",
			bpm,
			timing)
	}

	for _, invalid := range []int{0, 51, len(data) - 51, -1} {
		medTestOffset(data, 840, invalid)
		if _, _, err := readMED(bytes.NewReader(data), choice); err == nil {
			t.Errorf("accepted invalid subsong link %d", invalid)
		}
	}
}

func medTestSections(data []byte, base int, lists ...[]int) []byte {
	const settings = 52 + 63*8
	fields := base + settings
	medTestWord(data, fields+2, len(lists))
	medTestWord(data, fields+16, 4)
	medTestWord(data, fields+18, len(lists))
	sections := len(data)
	table := sections + 2*len(lists)
	medTestOffset(data, fields+4, table)
	medTestOffset(data, fields+8, sections)
	data = append(data, make([]byte, 6*len(lists))...)
	for position, list := range lists {
		number := len(lists) - position - 1
		medTestWord(data, sections+2*position, number)
		medTestOffset(data, table+4*number, len(data))
		header := make([]byte, 42)
		medTestWord(header, 40, len(list))
		data = append(data, header...)
		for _, block := range list {
			data = binary.BigEndian.AppendUint16(data, uint16(block))
		}
	}

	return data
}

func TestMEDSections(t *testing.T) {
	data := medTestSong(nil, 2, "Sections")
	medTestWord(data, 556, 301)
	medTestOffset(data, 16, len(data))
	data = append(data, make([]byte, 301*4)...)
	first := len(data) + 12
	data = medTestSections(data, 0, []int{300, 0x8001, 2, 300}, []int{2, 0})
	medTestOffset(data, first+32, len(data))
	data = append(data, 0, 1, 2, 2, 0, 4, 0, 2, 1, 0, 255, 255)
	_, selected, err := readMED(bytes.NewBuffer(data), nil)
	if err != nil {
		t.Fatal(err)
	}

	orders, err := selected.orders()
	if err != nil || !slices.Equal(orders.blocks, []int{300, 2, 0}) || !bytes.Equal(orders.list, []byte{0, 254, 255, 254, 1, 2}) || orders.jumps[1] != 4 {
		t.Fatalf("incorrect section sequence %+v: %v",
			orders,
			err)
	}
}

func TestMEDInvalidInput(t *testing.T) {
	data := medTestBank(medTestNotes(3), 0, bytes.Repeat([]byte{64}, 16))
	for size := range len(data) {
		if _, err := MED(bytes.NewReader(data[:size]), nil); err == nil {
			t.Fatalf("accepted truncated stream at %d", size)
		}
	}

	settings := 556
	table := medOffset(data[settings+4:])
	sequence := medOffset(data[table:])
	sections := medOffset(data[settings+8:])
	block := medOffset(data[920:])
	bank := medOffset(data[24:])
	sample := medOffset(data[bank:])
	for _, offset := range []int{8, 16, 24, 32, settings + 4, settings + 8, settings + 12, settings + 20, 840 + 44, 840 + 48, table, sequence + 32, 920, block + 4, bank, sample} {
		bad := bytes.Clone(data)
		medTestOffset(bad, offset, -1)
		if _, err := MED(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("invalid pointer or size at %d accepted", offset)
		}
	}

	for _, test := range []struct{ offset, value int }{
		{settings, 0}, {settings + 2, 257}, {settings + 16, 65}, {settings + 18, 0},
		{sections, 1}, {sequence + 40, 0xffff}, {sequence + 42, 1},
		{block, 0}, {block, 65}, {block + 2, 256}, {sample + 4, 0x80},
	} {
		bad := bytes.Clone(data)
		medTestWord(bad, test.offset, test.value)
		if _, err := MED(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("accepted malformed field %+v", test)
		}
	}

	for _, magic := range []string{"MMD4", "MCN1", "MMD/", "IMPM"} {
		bad := bytes.Clone(data)
		copy(bad, magic)
		if _, err := MED(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("accepted magic %q", magic)
		}
	}

	for _, offset := range []int{8, 10, 14, 272} {
		bad := medTestSynth(-1, nil, nil)
		base := medOffset(bad[medOffset(bad[24:]):]) + 6
		medTestWord(bad, base+offset, 129)
		if _, err := MED(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("accepted malformed synth field %d", offset)
		}
	}
}
