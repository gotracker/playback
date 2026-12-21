package modconv

import (
	"math/bits"
	"testing"

	modfile "github.com/gotracker/goaudiofile/music/tracked/mod"
	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
)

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
