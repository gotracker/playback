package format

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/gotracker/playback/format/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"
)

func mo3Fixture(version byte, music, samples []byte) []byte {
	packed := []byte{music[0]}
	for rest := music[1:]; len(rest) > 0; {
		count := min(8, len(rest))
		packed = append(packed, 0)
		packed = append(packed, rest[:count]...)
		rest = rest[count:]
	}

	data := binary.LittleEndian.AppendUint32([]byte{'M', 'O', '3', version}, uint32(len(music)))
	if version == 5 {
		packed = append(packed, 0xaa)
		data = binary.LittleEndian.AppendUint32(data, uint32(len(packed)))
	}

	return append(append(data, packed...), samples...)
}

func mo3TestMusic(flags uint32, channels byte, rows uint16, instruments, samples byte, tracks ...[]byte) []byte {
	head := make([]byte, 422)
	head[0], head[1], head[5], head[7] = channels, 1, 1, byte(len(tracks))
	head[9], head[11], head[13], head[14] = instruments, samples, 3, 125
	binary.LittleEndian.PutUint32(head[15:], flags)
	head[19], head[20], head[21] = 64, 128, 16
	for number := range channels {
		head[22+number], head[86+number] = 64, 128
	}

	data := append([]byte("MO3 test\x00\x00"), head...)
	data = append(data, 0)
	for number := range channels {
		data = append(data, number%byte(len(tracks)), 0)
	}

	data = binary.LittleEndian.AppendUint16(data, rows)
	for _, track := range tracks {
		data = binary.LittleEndian.AppendUint32(data, uint32(len(track)))
		data = append(data, track...)
	}

	return data
}

func TestMO3Music(t *testing.T) {
	for version := range byte(6) {
		music := mo3TestMusic(0x108, 2, 16, 0, 0, []byte{0})
		reader := bufio.NewReader(bytes.NewReader(mo3Fixture(version, music, []byte{42})))
		decoded, err := mo3ReadMusic(reader)
		if err != nil {
			t.Fatal(err)
		}

		if next, err := reader.ReadByte(); err != nil || next != 42 || decoded.dialect != mo3IT || decoded.rows(0) != 16 || string(decoded.name) != "MO3 test" {
			t.Fatalf("version %d: invalid music or audio boundary", version)
		}
	}
}

func TestMO3PatternOrders(t *testing.T) {
	const header = len("MO3 test\x00\x00")
	read := func(dialect uint32, patterns uint16, orders ...byte) error {
		music := mo3TestMusic(dialect, 1, 64, 0, 0, []byte{0})[:header+mo3HeaderSize]
		mo3LE.PutUint16(music[header+1:], uint16(len(orders)))
		mo3LE.PutUint16(music[header+5:], patterns)
		music = append(music, orders...)
		music = append(music, make([]byte, 2*patterns)...)
		for range patterns {
			music = mo3LE.AppendUint16(music, 64)
		}

		music = append(music, 1, 0, 0, 0, 0)
		_, err := mo3ReadMusic(bufio.NewReader(bytes.NewReader(mo3Fixture(5, music, nil))))
		return err
	}

	for _, dialect := range []uint32{mo3MOD, mo3XM} {
		if err := read(dialect, 256, 253); err != nil {
			t.Fatal(err)
		}

		for _, reserved := range []byte{254, 255} {
			if err := read(dialect, 256, 0, reserved); err == nil {
				t.Fatalf("dialect %x accepted reserved pattern %d", dialect, reserved)
			}
		}
	}

	for _, dialect := range []uint32{mo3S3M, mo3IT, mo3MTM} {
		if err := read(dialect, 1, 254, 0, 255); err != nil {
			t.Fatal(err)
		}

		for _, orders := range [][]byte{{254}, {255}, {254, 255, 0}, {1}} {
			if err := read(dialect, 1, orders...); err == nil {
				t.Fatalf("dialect %x accepted unplayable orders %v", dialect, orders)
			}
		}
	}
}

func TestMO3Delta(t *testing.T) {
	for _, test := range []struct {
		flags       uint16
		frames      uint32
		chunk, want []byte
	}{
		{0x2000, 3, []byte{0x0c, 0xc0}, []byte{1, 2, 1}},
		{0x4000, 3, []byte{0x0c, 0xc0}, []byte{1, 3, 4}},
		{0x2401, 1, []byte{0, 0xc0, 0}, []byte{1, 0, 0, 0}},
	} {
		sample := mo3Sample{flags: test.flags, frames: test.frames, chunk: test.chunk}
		if err := sample.decode(nil, 0); err != nil || !bytes.Equal(sample.pcm, test.want) {
			t.Fatalf("%#x: got %v, want %v: %v",
				test.flags,
				sample.pcm,
				test.want,
				err)
		}
	}
}

func TestMO3Pattern(t *testing.T) {
	track := []byte{0x24, 1, 48, 2, 0, 7, 0, 0x22, 0x30, 0x10, 0x11, 0x21, 5, 0}
	data := mo3TestMusic(2, 2, 4, 0, 0, track)
	music, err := mo3ReadMusic(bufio.NewReader(bytes.NewReader(mo3Fixture(5, data, nil))))
	if err != nil {
		t.Fatal(err)
	}

	cells, err := music.pattern(0)
	if err != nil || cells[0].effect != 11 || cells[0] != cells[3] || cells[4].mask != 0 || cells[7].param != 5 {
		t.Fatalf("track reuse: %+v, %v", cells, err)
	}

	for _, broken := range [][]byte{{1, 2, 0}, {0x12, 1, 48}} {
		music.tracks[0] = broken
		if _, err := music.pattern(0); err == nil {
			t.Errorf("accepted track %x", broken)
		}
	}
}

func mo3TestSample(flags uint16, length uint32, packed int32) []byte {
	header := make([]byte, 41)
	binary.LittleEndian.PutUint32(header, 8363)
	header[5], header[6], header[26] = 64, 128, 64
	binary.LittleEndian.PutUint32(header[8:], length)
	binary.LittleEndian.PutUint32(header[16:], length)
	binary.LittleEndian.PutUint16(header[20:], flags)
	binary.LittleEndian.PutUint32(header[35:], uint32(packed))
	return append([]byte("wave\x00\x00"), header...)
}

func mo3Compare(t *testing.T, packed []byte, unpacked song.Data) song.Data {
	t.Helper()
	loaded, err := readMO3(bytes.NewBuffer(packed), nil)
	if err != nil {
		t.Fatal(err)
	}

	render := func(data song.Data) []mixing.StereoFrame {
		var user settings.UserSettings
		user.Reset()
		player, err := machine.NewMachine(data, user)
		if err != nil {
			t.Fatal(err)
		}

		output := sampler.NewSampler(44100, 2, 1, nil)
		output.Stereo = &mixing.StereoMixer{}
		var frames []mixing.StereoFrame
		for range 9 {
			if err := player.Tick(output); err != nil {
				t.Fatal(err)
			}

			frames = append(frames, output.Stereo.Frames...)
		}

		return frames
	}

	want, got := render(unpacked), render(loaded)
	if !slices.ContainsFunc(want, func(frame mixing.StereoFrame) bool { return frame != (mixing.StereoFrame{}) }) {
		t.Fatal("silent reference")
	}

	if !slices.Equal(got, want) {
		for pos := range min(len(got), len(want)) {
			if got[pos] != want[pos] {
				t.Fatalf("frame %d: got %v, want %v",
					pos,
					got[pos],
					want[pos])
			}
		}

		t.Fatalf("frames %d, want %d", len(got), len(want))
	}

	return loaded
}

func TestMO3PatternRowLimit(t *testing.T) {
	for _, dialect := range []uint32{mo3S3M, mo3IT, mo3XM} {
		for _, rows := range []uint16{256, 257, 1024} {
			music := mo3TestMusic(dialect, 4, rows, 0, 0, []byte{0})
			loaded, err := readMO3(bytes.NewReader(mo3Fixture(5, music, nil)), nil)
			if rows > 256 {
				if err == nil {
					t.Errorf("dialect %x accepted %d rows", dialect, rows)
				}

				continue
			}

			if err != nil {
				t.Fatalf("dialect %x: %v", dialect, err)
			}

			pattern, err := loaded.GetPattern(0)
			if err != nil || len(pattern) != int(rows) {
				t.Fatalf("dialect %x: got %d rows, want %d (err %v)",
					dialect,
					len(pattern),
					rows,
					err)
			}
		}
	}
}

func TestMO3S3M(t *testing.T) {
	patch := []byte{0x21, 0x22, 16, 0, 0xf0, 0xf0, 0x44, 0x44, 0, 0, 1, 0}
	music := mo3TestMusic(0x0a, 4, 64, 0, 3,
		[]byte{0x12, 1, 48, 2, 1, 0x11, 0x22, 2, 0},
		[]byte{0x12, 1, 55, 2, 2, 0x10, 0x11, 1, 254, 0}, []byte{0}, []byte{0})
	clear(music[10+86 : 10+90])
	music = append(music, mo3TestSample(0x2010, 3, 2)...)
	music = append(music, mo3TestSample(0x10, 3, -1)...)
	music = append(music, mo3TestSample(0x8000, 12, 12)...)
	packed := mo3Fixture(5, music, append([]byte{0x0c, 0xc0}, patch...))

	plain := make([]byte, 528)
	plain[28], plain[29], plain[32], plain[34], plain[36] = 26, 16, 1, 3, 1
	plain[40], plain[41], plain[42] = 0x20, 0x13, 1
	copy(plain[44:], "SCRM")
	plain[48], plain[49], plain[50], plain[51], plain[53] = 64, 3, 125, 0xbe, 0xfc
	for index := range 32 {
		plain[64+index], plain[105+index] = 255, 0x20
	}

	copy(plain[64:], []byte{0, 16, 2, 3})
	copy(plain[97:], []byte{9, 0, 14, 0, 19, 0, 24, 0})
	for _, pos := range []int{144, 224, 304} {
		header := plain[pos:]
		header[0], header[14], header[16], header[24], header[28], header[31] = 1, 32, 3, 3, 64, 1
		binary.LittleEndian.PutUint32(header[32:], 8363)
		copy(header[76:], "SCRS")
	}

	plain[304], plain[318], plain[335] = 2, 0, 0
	copy(plain[320:], patch)
	copy(plain[380:], "SCRI")
	plain[384] = 2 + 64 + 12
	copy(plain[386:], []byte{0x20, 0x40, 2, 0x21, 0x47, 3, 0, 0x80, 4, 2, 0, 0x21, 254, 0})
	copy(plain[512:], []byte{1, 2, 1})
	control, err := s3m.S3M.LoadFromReader(bytes.NewReader(plain), nil)
	if err != nil {
		t.Fatal(err)
	}

	loaded := mo3Compare(t, packed, control).(*layout.Song)
	if patch := loaded.Instruments[2].Inst.(*instrument.OPL2); patch.Carrier.FrequencyMultiplier != 2 || !loaded.IsOPL2Enabled() {
		t.Fatal("missing FM patch or routing")
	}
}
