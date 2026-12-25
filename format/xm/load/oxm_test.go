package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"testing"

	xmfile "github.com/gotracker/goaudiofile/music/tracked/xm"
	xmLayout "github.com/gotracker/playback/format/xm/layout"
	xmPan "github.com/gotracker/playback/format/xm/panning"
	xmVolume "github.com/gotracker/playback/format/xm/volume"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/voice/pcm"
)

const (
	oxmToneFrames     = 4096
	oxmModuleSize     = 336
	oxmPatternSize    = 9
	oxmInstrumentSize = 263
	oxmSampleSize     = 40
)

func oxmTone(t *testing.T, size uint32, stereo bool) []byte {
	t.Helper()
	name := "testdata/tone-500hz.ogg"
	if stereo {
		name = "testdata/tone-stereo.ogg"
	}

	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}

	return append(binary.LittleEndian.AppendUint32(nil, size), data...)
}

func oxmModule(samples ...xmfile.SampleHeader) []byte {
	order := binary.LittleEndian
	data := make([]byte, oxmModuleSize+oxmPatternSize+oxmInstrumentSize+oxmSampleSize*len(samples))
	copy(data, "Extended Module: ")
	data[37] = 0x1a
	order.PutUint16(data[58:], 0x104)
	order.PutUint32(data[60:], oxmModuleSize-60)
	order.PutUint16(data[64:], 1)
	order.PutUint16(data[68:], 1)
	order.PutUint16(data[70:], 1)
	order.PutUint16(data[72:], 1)
	order.PutUint16(data[76:], 6)
	order.PutUint16(data[78:], 125)
	pattern := data[oxmModuleSize:]
	order.PutUint32(pattern, oxmPatternSize)
	order.PutUint16(pattern[5:], 1)
	instrument := pattern[oxmPatternSize:]
	order.PutUint32(instrument, oxmInstrumentSize)
	order.PutUint16(instrument[27:], uint16(len(samples)))
	order.PutUint32(instrument[29:], oxmSampleSize)
	for index, sample := range samples {
		instrument[33+index] = byte(index)
		header := instrument[oxmInstrumentSize+index*oxmSampleSize:]
		order.PutUint32(header, uint32(len(sample.SampleData)))
		order.PutUint32(header[4:], sample.LoopStart)
		order.PutUint32(header[8:], sample.LoopLength)
		header[12], header[14], header[15] = 64, byte(sample.Flags), 128
	}

	for _, sample := range samples {
		data = append(data, sample.SampleData...)
	}

	return data
}

func TestOXMOrdinaryPCM(t *testing.T) {
	deltas := []byte{1, 2, 3, 4, 'O', 'g', 'g', 'S', 0, 1}
	data := oxmModule(xmfile.SampleHeader{SampleData: deltas})
	file, err := readXMFile(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}

	want := []byte{1, 3, 6, 10, 89, 192, 39, 122, 122, 123}
	if got := file.Instruments[0].Samples[0].SampleData; !bytes.Equal(got, want) {
		t.Fatalf("ordinary XM PCM: got %v, want %v",
			got,
			want)
	}
}

func TestOXMMixedSamples(t *testing.T) {
	const (
		loopStart  = 3584
		loopLength = 384
	)

	data := oxmModule(
		xmfile.SampleHeader{SampleData: []byte{32, 32, 128}},
		xmfile.SampleHeader{Flags: 1, LoopStart: loopStart, LoopLength: loopLength, SampleData: oxmTone(t, oxmToneFrames, false)},
		xmfile.SampleHeader{Flags: xmfile.SampleFlag16Bit | 1, LoopStart: 2 * loopStart, LoopLength: 2 * loopLength, SampleData: oxmTone(t, 2*oxmToneFrames, false)},
		xmfile.SampleHeader{Flags: xmfile.SampleFlag16Bit | xmfile.SampleFlagStereo | 1, LoopStart: 4 * loopStart, LoopLength: 4 * loopLength, SampleData: oxmTone(t, 4*oxmToneFrames, true)},
		xmfile.SampleHeader{Flags: xmfile.SampleFlag16Bit | xmfile.SampleFlagStereo, SampleData: []byte{0, 32, 0, 32, 0, 192, 0, 32}})
	loaded, err := readXM(bytes.NewReader(data), nil)
	if err != nil {
		t.Fatal(err)
	}

	song := loaded.(*xmLayout.Song[period.Amiga])
	if len(song.Instruments) != 5 {
		t.Fatalf("got %d samples", len(song.Instruments))
	}

	for slot, length := range []int{3, oxmToneFrames, oxmToneFrames, oxmToneFrames, 2} {
		if got := song.InstrumentNoteMap[0][slot]; got != slot {
			t.Fatalf("key %d selects sample %d",
				slot,
				got)
		}

		payload := song.Instruments[slot].Inst.(*instrument.PCM[xmVolume.XmVolume, xmVolume.XmVolume, xmPan.Panning])
		if got := payload.Sample.Length(); got != length {
			t.Fatalf("sample %d: got %d frames, want %d",
				slot,
				got,
				length)
		}

		reader := pcm.NewFrameReader(payload.Sample)
		check := func(frame int, want ...float64) {
			t.Helper()
			got, err := reader.ReadFrame(frame)
			if err != nil || int(got.Channels) != len(want) {
				t.Fatalf("sample %d frame %d: %v (%v)",
					slot,
					frame,
					got,
					err)
			}

			for channel, value := range want {
				if delta := math.Abs(float64(got.Get(channel)) - value); math.IsNaN(delta) || delta > 0.04 {
					t.Fatalf("sample %d frame %d channel %d: got %g, want %g",
						slot,
						frame,
						channel,
						got.Get(channel),
						value)
				}
			}
		}

		switch slot {
		case 0:
			check(1, 0.5)
			check(2, -0.5)

		case 1, 2, 3:
			if slot == 3 {
				check(1028, 0.5, 0)
				check(loopStart+8, 0, -0.25)
			} else {
				check(1028, 0.5)
				check(loopStart+12, -0.5)
			}

			pos, wrapped := payload.Loop.CalcPos(loopStart+loopLength, length)
			if !wrapped || pos != loopStart {
				t.Fatalf("sample %d loop: pos %d, wrapped %t",
					slot,
					pos,
					wrapped)
			}

		case 4:
			check(0, 0.25, -0.5)
			check(1, 0.5, -0.25)
		}
	}
}

func TestOXMMonoWithStereoFlag(t *testing.T) {
	const flags = xmfile.SampleFlag16Bit | xmfile.SampleFlagStereo | 1
	data := oxmModule(xmfile.SampleHeader{Flags: flags, LoopStart: 2048, LoopLength: 4096, SampleData: oxmTone(t, 2*oxmToneFrames, false)})
	file, err := readXMFile(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}

	sample := file.Instruments[0].Samples[0]
	if sample.Flags != flags&^xmfile.SampleFlagStereo || sample.Length != oxmToneFrames || len(sample.SampleData) != oxmToneFrames || sample.LoopStart != 1024 || sample.LoopLength != 2048 {
		t.Fatalf("mono fallback: flags %#x, length %d, loop %d+%d",
			sample.Flags,
			sample.Length,
			sample.LoopStart,
			sample.LoopLength)
	}
}

func TestOXMInstrumentOrder(t *testing.T) {
	const (
		instrumentOffset = oxmModuleSize + oxmPatternSize
		payloadOffset    = instrumentOffset + oxmInstrumentSize + oxmSampleSize
	)

	for _, version := range []uint16{0x103, 0x104} {
		data := oxmModule(xmfile.SampleHeader{SampleData: oxmTone(t, oxmToneFrames, false)})
		binary.LittleEndian.PutUint16(data[58:], version)
		if version == 0x103 {
			pattern := bytes.Clone(data[oxmModuleSize:instrumentOffset])
			copy(data[oxmModuleSize:], data[instrumentOffset:payloadOffset])
			copy(data[payloadOffset-oxmPatternSize:], pattern)
		} else {
			binary.LittleEndian.PutUint16(data[68:], 64)
		}

		reader := bytes.NewBuffer(append(data, "XTPM"...))
		file, err := readXMFile(reader)
		if err != nil {
			t.Fatal(err)
		}

		if file.Instruments[0].Samples[0].Length != oxmToneFrames || reader.String() != "XTPM" {
			t.Fatalf("XM %#x: incorrect sample length or extension offset", version)
		}
	}
}

func TestOXMInvalidData(t *testing.T) {
	const sampleOffset = oxmModuleSize + oxmPatternSize + oxmInstrumentSize
	valid := oxmTone(t, oxmToneFrames, false)
	badVorbis := bytes.Clone(valid)
	page := badVorbis[4:]
	page = page[:oxmPageSize(page)]
	page[27+int(page[26])] = 0
	binary.LittleEndian.PutUint32(page[22:], oxmPageChecksum(page))
	if _, err := decodeOXM(make([]byte, oxmSampleSize), badVorbis, maxXMSampleSize); !errors.Is(err, errOXMHeaders) {
		t.Fatalf("expected rejection before Vorbis decoder setup, got %v", err)
	}

	oversized := oxmModule(xmfile.SampleHeader{SampleData: valid})
	binary.LittleEndian.PutUint32(oversized[sampleOffset:], math.MaxUint32)
	if _, err := readXMFile(bytes.NewReader(oversized)); err == nil || errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("stored size not rejected before payload read: %v", err)
	}

	for _, test := range []struct {
		name    string
		payload []byte
		flags   xmfile.SampleFlags
	}{
		{"zero-size", oxmTone(t, 0, false), 0},
		{"oversized", oxmTone(t, math.MaxUint32, false), 0},
		{"partial-frame", oxmTone(t, 3, false), xmfile.SampleFlag16Bit},
		{"short-audio", oxmTone(t, oxmToneFrames+1, false), 0},
		{"unexpected-stereo", oxmTone(t, oxmToneFrames, true), 0},
		{"invalid-vorbis", badVorbis, 0},
		{"chained", append(bytes.Clone(valid), valid[4:]...), 0},
		{"partial-pcm", []byte{1, 2, 3}, xmfile.SampleFlag16Bit},
	} {
		t.Run(test.name, func(t *testing.T) {
			data := oxmModule(xmfile.SampleHeader{Flags: test.flags, SampleData: test.payload})
			if _, err := readXMFile(bytes.NewReader(data)); err == nil {
				t.Fatal("accepted malformed sample")
			}
		})
	}

	data := oxmModule(xmfile.SampleHeader{SampleData: valid})
	if _, err := readXMFile(bytes.NewReader(data[:len(data)-1])); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated stored sample: %v", err)
	}
}

func TestOXMBankLimit(t *testing.T) {
	const instrumentOffset = oxmModuleSize + oxmPatternSize
	for _, decoded := range []uint32{64, oxmToneFrames} {
		payload := oxmTone(t, decoded, false)
		data := oxmModule(xmfile.SampleHeader{SampleData: payload}, xmfile.SampleHeader{SampleData: []byte{1}})
		binary.LittleEndian.PutUint16(data[70:], 0)
		reader := bytes.NewReader(data[instrumentOffset:])
		raw, err := readXMInstrumentHeader(reader)
		if err != nil {
			t.Fatal(err)
		}

		remaining := max(decoded, uint32(len(payload)))
		if _, err := readXMInstrument(reader, data[:oxmModuleSize], raw, &remaining); err == nil || remaining != 0 || reader.Len() != 1 {
			t.Fatalf("decoded %d: budget %d, unread %d, error %v",
				decoded,
				remaining,
				reader.Len(),
				err)
		}
	}
}

func TestOXMIncompleteOggIsPCM(t *testing.T) {
	valid := oxmTone(t, oxmToneFrames, false)
	badCRC := bytes.Clone(valid)
	badCRC[len(badCRC)-1] ^= 1
	for _, payload := range [][]byte{badCRC, valid[:len(valid)-1], append(valid, 0)} {
		data := oxmModule(xmfile.SampleHeader{SampleData: payload})
		file, err := readXMFile(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}

		ordinary, err := xmfile.Read(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}

		if !bytes.Equal(file.Instruments[0].Samples[0].SampleData, ordinary.Instruments[0].Samples[0].SampleData) {
			t.Fatal("non-Ogg payload was not preserved as ordinary PCM")
		}
	}
}
