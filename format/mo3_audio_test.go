package format

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/gotracker/playback/format/common"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/instrument"
)

func mo3TestPage(serial, number, flags, frames byte, packets ...[]byte) []byte {
	page := make([]byte, 27)
	copy(page, "OggS")
	page[5], page[6], page[14], page[18], page[26] = flags, frames, serial, number, byte(len(packets))
	for _, packet := range packets {
		page = append(page, byte(len(packet)))
	}

	for _, packet := range packets {
		page = append(page, packet...)
	}

	var crc uint32
	for _, value := range page {
		crc ^= uint32(value) << 24
		for range 8 {
			if crc>>31 != 0 {
				crc = crc<<1 ^ 0x04c11db7
			} else {
				crc <<= 1
			}
		}
	}

	binary.LittleEndian.PutUint32(page[22:], crc)
	return page
}

func mo3TestVorbis(cubic ...int) []byte {
	return mo3TestVorbisSetup(cubic, [2]int{})
}

func mo3TestVorbisSetup(cubic []int, residues ...[2]int) []byte {
	identification := make([]byte, 30)
	copy(identification, "\x01vorbis")
	identification[11], identification[28], identification[29] = 1, 0x66, 1
	binary.LittleEndian.PutUint32(identification[12:], 44100)
	comment := make([]byte, 16)
	copy(comment, "\x03vorbis")
	comment[15] = 1
	setup := []byte("\x05vorbis")
	var offset int
	put := func(value, count int) {
		for bit := range count {
			if offset%8 == 0 {
				setup = append(setup, 0)
			}

			setup[7+offset/8] |= byte((value>>bit)&1) << (offset % 8)
			offset++
		}
	}

	put(len(cubic), 8)
	for _, root := range cubic {
		entries := root * root * root
		put(0x564342, 24)
		put(3, 16)
		put(entries, 24)
		put(2, 2)
		put(1, 6)
		put(1, 6)
		put(0, entries-2)
		put(1, 4)
		put(0, 64+4+1+root)
	}

	put(0x564342, 24)
	put(1, 16)
	put(2, 24)
	put(0, 2+10+4)
	put(0, 6+16)
	put(0, 6)
	put(1, 16)
	put(1, 5)
	put(0, 4+3+2+8+2)
	put(5, 4)
	put(1, 5)
	put(len(residues)-1, 6)
	for _, bounds := range residues {
		put(0, 16)
		put(bounds[0], 24)
		put(bounds[1], 24)
		put(0, 24+6+8+4)
	}

	put(0, 6+16+1+1+2+24)
	put(0, 6+1+16+16+8)
	put(1, 1)
	return append(mo3TestPage(7, 0, 2, 0, identification), mo3TestPage(7, 1, 0, 0, comment, setup)...)
}

func TestVorbisResidueBounds(t *testing.T) {
	for _, bounds := range [][2]int{{0, 16}, {16, 16}, {16, 8}} {
		header := mo3TestVorbisSetup(nil, [2]int{0, 8}, bounds)
		if valid := common.ValidVorbisHeaders(bytes.NewReader(header), 1, false); valid != (bounds[0] <= bounds[1]) {
			t.Errorf("residue bounds %v: valid=%t", bounds, valid)
		}
	}
}

func TestMO3VorbisCubicCodebook(t *testing.T) {
	for _, root := range []int{3, 4, 5, 6, 7, 8, 9, 10} {
		payload := append(mo3TestVorbis(root), mo3TestPage(7, 2, 4, 32, []byte{0}, []byte{0})...)
		music := mo3TestMusic(2, 1, 8, 0, 1, []byte{0})
		music = append(music, mo3TestSample(0x3000, 32, int32(len(payload)))...)
		if _, err := readMO3(bytes.NewReader(mo3Fixture(5, music, payload)), nil); err != nil {
			t.Errorf("%d cubed entries: %v", root, err)
		}
	}
}

func TestMO3Codecs(t *testing.T) {
	header := mo3TestVorbis()
	page := func(serial byte) []byte {
		return mo3TestPage(serial, 2, 4, 32, []byte{0}, []byte{0})
	}

	shared := mo3TestSample(0x7001, 32, int32(len(page(8))))
	binary.LittleEndian.PutUint16(shared[45:], uint16(len(header)))
	shared = append(shared, 1, 0)
	full := append(header, page(7)...)
	frame := make([]byte, 417)
	copy(frame, []byte{0xff, 0xfb, 0x90, 0xc0})
	mpeg := bytes.Repeat(frame, 2)
	compressed := mo3TestSample(0x1001, 32, int32(len(mpeg)))
	compressed[45] = 16
	music := mo3TestMusic(2, 1, 8, 0, 3, []byte{0x12, 1, 48, 2, 0})
	music = append(music, shared...)
	music = append(music, mo3TestSample(0x3000, 32, int32(len(full)))...)
	music = append(music, compressed...)
	bank := append(append(page(8), full...), mpeg...)
	loaded, err := readMO3(bytes.NewReader(mo3Fixture(5, music, bank)), nil)
	if err != nil {
		t.Fatal(err)
	}

	for slot, inst := range loaded.(*layout.Song).Instruments {
		pcm := inst.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
		if got := pcm.Sample.Length(); got != 32 {
			t.Fatalf("sample %d has %d frames", slot, got)
		}
	}

	bank[0] = 0
	if _, err := readMO3(bytes.NewReader(mo3Fixture(5, music, bank)), nil); err == nil {
		t.Fatal("accepted malformed shared Ogg page")
	}

	music = mo3TestMusic(2, 1, 8, 0, 1, []byte{0})
	music = append(music, mo3TestSample(0x1001, 32, 10)...)
	oversized := []byte{'I', 'D', '3', 4, 0, 0, 127, 127, 127, 127}
	if _, err := readMO3(bytes.NewReader(mo3Fixture(5, music, oversized)), nil); err == nil {
		t.Fatal("accepted oversized ID3 tag")
	}
}

func TestMO3Invalid(t *testing.T) {
	music := mo3TestMusic(2, 1, 8, 0, 1, []byte{0x12, 1, 48, 2, 0})
	for _, sample := range [][]byte{
		mo3TestSample(0, 4, -1),
		mo3TestSample(1, 0xffffffff, 0),
		mo3TestSample(0x8000, 12, 11),
		mo3TestSample(0x2000, 15, 2),
		mo3TestSample(0x3000, 8, 12),
		mo3TestSample(0x1000, 8, 12),
		mo3TestSample(0x6000, 8, 12),
		append(mo3TestSample(0x7000, 8, 12), 1, 0),
	} {
		packed := mo3Fixture(5, append(music, sample...), make([]byte, 12))
		if _, err := readMO3(bytes.NewReader(packed), nil); err == nil {
			t.Errorf("accepted sample %x", sample)
		}
	}

	packed := mo3Fixture(5, append(music, mo3TestSample(0, 4, 0)...), []byte{1, 2, 3, 4})
	for end := range len(packed) {
		if _, err := readMO3(bytes.NewReader(packed[:end]), nil); err == nil {
			t.Fatalf("accepted truncation at %d", end)
		}
	}

	for _, pos := range []int{0, 3, 7, 11} {
		damaged := bytes.Clone(packed)
		damaged[pos] = 255
		if _, err := readMO3(bytes.NewReader(damaged), nil); err == nil {
			t.Errorf("accepted damaged container field %d", pos)
		}
	}
}
