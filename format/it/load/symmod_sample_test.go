package load

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func symMODTestInstruments(queue bool) []byte {
	data := make([]byte, 3*256)
	copy(data, "First")
	copy(data[256:], "Second")
	virtual := data[512:]
	copy(virtual, "ViRT")
	virtual[15], virtual[17], virtual[19] = 2, 20, 4
	copy(virtual[20:], []byte{0, 36, 100, 0, 0, 36, 100, 1})
	if queue {
		virtual[140] = 2
	}

	return data
}

func TestSymMODVirtualSources(t *testing.T) {
	module := symMODModule{boost: 2500, samples: [][]byte{bytes.Repeat([]byte{64}, 2048), bytes.Repeat([]byte{192}, 512)}}
	module.instruments = symMODTestInstruments(true)
	bank, err := module.sampleBank()
	if err != nil {
		t.Fatal(err)
	}

	queue := bank[2].pcm
	if len(queue) != 2560 || queue[2047] <= 0 || queue[2048] >= 0 || queue[2559] >= 0 {
		t.Fatal("second virtual voice did not start at frame 2048")
	}

	module.instruments = symMODTestInstruments(false)
	bank, err = module.sampleBank()
	if err != nil {
		t.Fatal(err)
	}

	if mixed := bank[2].pcm; len(mixed) != 2048 || mixed[511] != 0 || mixed[512] <= 0 {
		t.Fatal("simultaneous opposite samples should cancel only during overlap")
	}

	virtual := module.instrument(2)
	virtual[7], virtual[19] = 1, 10
	clear(virtual[20:128])
	virtual[37] = 1
	binary.BigEndian.PutUint32(virtual[28:], 1<<16)
	binary.BigEndian.PutUint32(virtual[44:], 50<<16)
	bank, err = module.sampleBank()
	if err != nil {
		t.Fatal(err)
	}

	if morph := bank[2].pcm; len(morph) != 20*4*80 || morph[0] <= 0 || morph[len(morph)-1] >= 0 || bank[2].rate != 80920 {
		t.Fatal("transwave did not morph between the selected loops")
	}

	virtual[21] = 2
	if _, err := module.sampleBank(); err == nil {
		t.Fatal("recursive virtual instrument accepted")
	}
}
