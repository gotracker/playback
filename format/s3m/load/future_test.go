package load

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"io"
	"testing"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/note"
)

func futureFixture(magic string) []byte {
	start := 100
	if magic == "FC14" {
		start = 180
	}

	patterns := start + 26
	frequency := patterns + 128
	volume := frequency + 128
	samples := volume + 128
	data := make([]byte, samples)
	copy(data, magic)
	for index, value := range []int{26, patterns, 128, frequency, 128, volume, 128, samples, 0} {
		binary.BigEndian.PutUint32(data[4+4*index:], uint32(value))
	}

	copy(data[start:], []byte{0, 2, 1, 1, 0, 0, 1, 0, 0, 1, 0, 0, 3})
	copy(data[start+13:], []byte{0, 0xfe, 0, 1, 0, 0, 1, 0, 0, 1, 0, 0, 2})
	copy(data[patterns:], []byte{22, 0, 0, 0, 0x49, 0})
	copy(data[frequency:], []byte{0xe2, 10, 0, 12, 0xe0, 2})
	copy(data[frequency+64:], []byte{0xe2, 11, 0, 7, 0xe0, 2})
	copy(data[volume:], []byte{1, 0, 0, 0, 0, 64, 16, 0xe0, 5})
	copy(data[volume+64:], []byte{1, 1, 0, 0, 0, 32, 8, 0xe0, 5})
	if magic == "FC14" {
		binary.BigEndian.PutUint32(data[36:], uint32(samples))
		data[100], data[101] = 2, 2
		data = append(data, 64, 64, 192, 192, 32, 32, 224, 224)
	}

	return data
}

func TestFutureComposerReader(t *testing.T) {
	for _, magic := range []string{"SMOD", "FC14"} {
		data := futureFixture(magic)
		for _, size := range []uint32{26, 0} {
			binary.BigEndian.PutUint32(data[4:], size)
			module, err := readFutureModule(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}

			if module.fc14 != (magic == "FC14") || len(module.orders) != 26 || module.orders[12] != 3 || module.patterns[0] != 22 || module.frequency[65] != 11 || module.volume[69] != 32 {
				t.Fatalf("%s: misaligned tables with sequence size %d",
					magic,
					size)
			}
		}

		for _, offset := range []int{0, 4, 8, 12, 16, 20, 24, 28, 32, 36} {
			bad := bytes.Clone(data)
			binary.BigEndian.PutUint32(bad[offset:], 0xffffffff)
			if _, err := readFutureModule(bytes.NewReader(bad)); err == nil {
				t.Errorf("%s: accepted corrupt field at %d",
					magic,
					offset)
			}
		}

		if _, err := readFutureModule(bytes.NewReader(data[:len(data)-9])); err == nil {
			t.Errorf("%s: accepted truncated volume table", magic)
		}
	}
}

func TestFutureComposerSampleBank(t *testing.T) {
	for _, magic := range []string{"SMOD", "FC14"} {
		data := futureFixture(magic)
		base := int(binary.BigEndian.Uint32(data[32:]))
		waves := bytes.Clone(data[base:])
		copy(data[40:], []byte{0, 2, 0, 1, 0, 3, 0, 2})
		data = append(data[:base], 0, 1, 2, 3, 4, 5, 6, 7)
		next := byte(4)
		if magic == "FC14" {
			next = 6
			data = append(data, 8, 9, 10, 11)
			binary.BigEndian.PutUint32(data[36:], uint32(len(data)))
			data = append(data, waves...)
		}

		module, err := readFutureModule(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}

		bank, err := module.sampleBank()
		if err != nil {
			t.Fatal(err)
		}

		if bank[0].loopStart != 1 || bank[0].loopEnd != 7 || bank[0].pcm[6] != 6 || bank[1].pcm[0] != next {
			t.Fatalf("%s: loop extension changed the next sample", magic)
		}

		if magic == "SMOD" {
			if len(bank) != 57 || bank[10].pcm[16] != 63 || bank[11].pcm[16] != 192 || bank[26].pcm[16] != 127 || bank[56].loopEnd != 48 {
				t.Fatal("incorrect built-in waveforms")
			}
		} else if len(bank) != 90 || !bytes.Equal(bank[11].pcm, waves[4:]) || bank[11].loopEnd != 4 {
			t.Fatal("incorrect FC14 waveforms")
		}

		short, err := readFutureModule(bytes.NewReader(data[:len(data)-1]))
		if err != nil {
			t.Fatal(err)
		}

		if _, err := short.sampleBank(); err == nil {
			t.Fatalf("%s: accepted truncated sample bank", magic)
		}
	}
}

func TestFutureComposerOrders(t *testing.T) {
	for _, magic := range []string{"SMOD", "FC14"} {
		data, err := FutureComposer(bytes.NewReader(futureFixture(magic)), nil)
		if err != nil {
			t.Fatal(err)
		}

		loaded := data.(*layout.Song)
		if !loaded.IsMOD() || !loaded.IsAmiga() || loaded.NumChannels != 4 || len(loaded.OrderList) != 2 || loaded.InitialTempo != 3 || loaded.InitialBPM != 125 {
			t.Fatalf("%s: invalid MOD playback settings", magic)
		}

		for order, pattern := range loaded.Patterns {
			row := pattern[0].(futureRow)
			if len(pattern) != 2 || len(row.ticks) != 3-order || row.Row[0].Instrument != byte(12-order) || row.Row[0].GetNote() != note.Normal(48-4*order) || int(row.Row[0].Volume) != 32<<order {
				t.Fatalf("%s order %d: incorrect transpose, break or timing: %+v",
					magic,
					order,
					row)
			}
		}
	}
}

func TestFutureComposerBuiltinBank(t *testing.T) {
	const referenceCRC = 0x17c91a2b
	var pcm []byte
	for wave := range 47 {
		pcm = append(pcm, futureBuiltin(wave)...)
	}

	if len(pcm) != 1344 || crc32.ChecksumIEEE(pcm) != referenceCRC {
		t.Fatalf("SMOD bank: %d bytes with CRC32 %08x",
			len(pcm),
			crc32.ChecksumIEEE(pcm))
	}
}

func TestFutureComposerSubSample(t *testing.T) {
	raw := futureFixture("FC14")
	raw[100], raw[101] = 0, 0
	raw[47] = 1
	freq := binary.BigEndian.Uint32(raw[16:])
	copy(raw[freq+64:], []byte{0xe9, 1, 3, 0, 0xe1})
	raw = raw[:binary.BigEndian.Uint32(raw[32:])]
	raw = append(raw, "SSMP"...)
	headers := make([]byte, 160)
	copy(headers[3*16+4:], []byte{0, 1, 0, 0, 0, 2})
	raw = append(raw, headers...)
	raw = append(raw, 192, 192, 192, 192)
	for _, size := range []int{len(raw) - 5, len(raw) - 1} {
		if _, err := FutureComposer(bytes.NewReader(raw[:size]), nil); err == nil {
			t.Fatal("accepted truncated SSMP data")
		}
	}

	player, out := futurePlayer(t, raw)
	if err := player.Tick(out); err != nil {
		t.Fatal(err)
	}

	inst, err := player.GetChannelInstrument(0)
	if err != nil || inst == nil {
		t.Fatalf("missing subsample: %v", err)
	}

	index, _ := inst.GetID().GetIndexAndSample()
	if index != 103 || out.Stereo.Frames[959][0] >= 0 {
		t.Fatalf("E9 selected sample %d, expected negative PCM from slot 104", index+1)
	}
}

func TestFutureComposerBounds(t *testing.T) {
	data := futureFixture("SMOD")
	input := bytes.NewReader(make([]byte, futureFileLimit+100))
	if _, err := FutureComposer(io.MultiReader(bytes.NewReader(data), input), nil); err == nil || input.Len() != len(data)+99 {
		t.Fatalf("file limit: %d unread, error %v",
			input.Len(),
			err)
	}

	const count = 256
	long := make([]byte, 100+count*13+192)
	copy(long, "SMOD")
	for index, value := range []int{count * 13, len(long) - 192, 64, len(long) - 128, 64, len(long) - 64, 64, len(long)} {
		binary.BigEndian.PutUint32(long[4+index*4:], uint32(value))
	}

	long[112] = 255
	if _, err := FutureComposer(bytes.NewReader(long), nil); err == nil {
		t.Fatal("unbounded tick expansion")
	}

	long[112] = 0
	loaded, err := FutureComposer(bytes.NewReader(long), nil)
	if err != nil {
		t.Fatal(err)
	}

	var rows int
	for _, pattern := range loaded.(*layout.Song).Patterns {
		rows += len(pattern)
	}

	if rows != 32*count || len(loaded.GetOrderList()) > 254 {
		t.Fatalf("incorrect packing for full sequence table: %d rows", rows)
	}
}
