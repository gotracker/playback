package modconv

import (
	"bytes"
	"encoding/binary"
	"math/bits"
	"testing"

	modfile "github.com/gotracker/goaudiofile/music/tracked/mod"
	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
)

func TestNoiseTrackerCommands(t *testing.T) {
	for _, marker := range []string{"N.T.", "M&K!", "FEST"} {
		data := make([]byte, 1084+1024)
		data[950] = 1
		copy(data[1080:], marker)
		copy(data[1084:], []byte{0, 0, 0x0f, 0x28, 0, 0, 0x0d, 0x12})
		file, err := Read(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}

		want := []byte{0x80, 'A' - '@', 0x28, 0x81, 'C' - '@', 0, 0}
		if !bytes.HasPrefix(file.Patterns[0].Data, want) {
			t.Fatalf("%s: packed row starts with % x",
				marker,
				file.Patterns[0].Data[:len(want)])
		}
	}
}

func TestNoiseTrackerCompatibility(t *testing.T) {
	const (
		headerSize  = 1084
		patternSize = 1024
	)

	raw := make([]byte, headerSize+2*patternSize)
	raw[950], raw[953] = 2, 1
	copy(raw[1080:], "M.K.")
	for pattern := range 2 {
		copy(raw[headerSize+pattern*patternSize:], []byte{1, 0xac, 0x1d, 0, 0, 0, 0x0e, 0, 0, 0, 0x0f, 31})
	}

	for _, test := range []struct {
		name       string
		offset     int
		value      byte
		compatible bool
	}{
		{"one break per pattern", 950, 2, true},
		{"nonzero break row", headerSize + 3, 0x32, false},
		{"filter", headerSize + 7, 1, true},
		{"empty sample with volume", 45, 64, false},
		{"outside Amiga range", headerSize, 4, false},
		{"tremolo", headerSize + 6, 7, false},
		{"panning", headerSize + 6, 8, false},
		{"offset", headerSize + 6, 9, false},
		{"two breaks", headerSize + 6, 0x0d, false},
		{"extended", headerSize + 7, 2, false},
		{"tempo", headerSize + patternSize + 11, 32, false},
	} {
		data := bytes.Clone(raw)
		data[test.offset] = test.value
		source, err := ReadSource(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}

		if IsNoiseTracker(source) != test.compatible {
			t.Errorf("wrong NoiseTracker classification: %s", test.name)
		}
	}

	for _, length := range []int{65534, 65536} {
		data := append(bytes.Clone(raw), make([]byte, length)...)
		binary.BigEndian.PutUint16(data[42:], uint16(length/2))
		source, err := ReadSource(bytes.NewReader(data))
		if err != nil || IsNoiseTracker(source) != (length < 65536) {
			t.Errorf("NoiseTracker sample length %d: wrong classification or error %v",
				length,
				err)
		}
	}
}

func TestWOWSampleBoundary(t *testing.T) {
	const (
		headerSize = 1084
		blockSize  = 1024
	)

	pcm := []byte{32, 64, 96, 127}
	base := make([]byte, headerSize+blockSize)
	base[43], base[45], base[49], base[950] = 2, 64, 1, 1
	copy(base[1080:], "M.K.")
	copy(base[headerSize:], []byte{1, 0xac, 0x10, 0})
	control := append(bytes.Clone(base), pcm...)
	wow := append(bytes.Clone(base), make([]byte, blockSize)...)
	copy(wow[headerSize+28:], []byte{1, 0x53, 0x10, 0})
	wow = append(wow, pcm...)
	for _, test := range []struct {
		name               string
		raw                []byte
		channels, patterns int
	}{
		{"four channels", control, 4, 1},
		{"eight channels", wow, 8, 1},
		{"odd padding", append(bytes.Clone(wow), 0x7f), 8, 1},
		{"attached data", append(bytes.Clone(control), bytes.Repeat([]byte{0xff}, blockSize)...), 4, 1},
		{"unlisted pattern", append(append(bytes.Clone(base), make([]byte, blockSize)...), pcm...), 4, 2},
	} {
		source, err := ReadSource(bytes.NewReader(test.raw))
		if err != nil {
			t.Fatal(err)
		}

		if len(source.Patterns) != test.patterns || len(source.Patterns[0][0]) != test.channels || !bytes.Equal(source.Samples[0], pcm) {
			t.Errorf("%s: %d patterns, %d channels, sample %x",
				test.name,
				len(source.Patterns),
				len(source.Patterns[0][0]),
				source.Samples[0])
		}
	}
}

func TestWOWPatternValidation(t *testing.T) {
	const (
		headerSize  = 1084
		blockSize   = 1024
		sampleStart = headerSize + 2*blockSize
	)

	raw := make([]byte, sampleStart)
	raw[43], raw[45], raw[73], raw[75], raw[950] = 1, 64, 2, 64, 1
	copy(raw[1080:], "M.K.")
	copy(raw[headerSize+28:], []byte{1, 0xac, 0x20, 0})
	raw = append(raw, 0x11, 0x22, 32, 64, 96, 127)
	for _, malformed := range []int{0, 16, 17} {
		for cell := range malformed {
			raw[headerSize+blockSize+4*cell] = 0x20
		}

		source, err := ReadSource(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}

		start := sampleStart
		if malformed > 16 {
			start -= blockSize
		}

		if IsWOW(source) != (malformed <= 16) || !bytes.Equal(source.Samples[0], raw[start:start+2]) || !bytes.Equal(source.Samples[1], raw[start+2:start+6]) {
			t.Fatalf("%d malformed cells: wrong layout or one-word sample offset", malformed)
		}
	}
}

func TestMODLoopHeaders(t *testing.T) {
	words := func(count int) modfile.WordLength { return modfile.WordLength(bits.ReverseBytes16(uint16(count))) }
	for _, test := range []struct {
		channels, length, start, span int
		begin, end, size              int
	}{
		{4, 32, 12, 6, 12, 24, 32},
		{4, 32, 10, 6, 20, 32, 32},
		{4, 32, 12, 11, 24, 32, 32},
		{4, 32, 15, 11, 0, 0, 32},
		{4, 32, 0, 4, 0, 0, 32},
		{6, 32, 0, 4, 0, 8, 32},
		{4, 8, 0, 4, 0, 8, 8},
		{4, 32, 2, 2, 4, 8, 32},
		{6, 2, 0, 1, 0, 0, 0},
	} {
		header := modfile.InstrumentHeader{Len: words(test.length / 2), LoopStart: words(test.start), LoopEnd: words(test.span)}
		converted, err := convertMODInstrumentToS3M(0, &header, make([]byte, test.length), test.channels)
		if err != nil {
			t.Fatal(err)
		}

		info := converted.Ancillary.(*s3mfile.SCRSDigiplayerHeader)
		if int(info.Length.Lo) != test.size || len(converted.Sample) != test.size || int(info.LoopBegin.Lo) != test.begin || int(info.LoopEnd.Lo) != test.end || info.Flags.IsLooped() != (test.end != 0) {
			t.Fatalf("%+v: size %d loop [%d,%d) flags %v",
				test,
				info.Length.Lo,
				info.LoopBegin.Lo,
				info.LoopEnd.Lo,
				info.Flags)
		}
	}
}
