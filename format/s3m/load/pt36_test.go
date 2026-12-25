package load

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/instrument"
)

func pt36TestChunk(tag string, body []byte) []byte {
	chunk := make([]byte, 8)
	copy(chunk, tag)
	binary.BigEndian.PutUint32(chunk[4:], uint32(8+len(body)))
	return append(chunk, body...)
}

func pt36TestWrapper(chunks ...[]byte) []byte {
	data := []byte("FORM\x00\x00\x00\x00MODL")
	for _, chunk := range chunks {
		data = append(data, chunk...)
	}

	binary.BigEndian.PutUint32(data[4:], uint32(len(data)-8))
	binary.BigEndian.PutUint32(data[16:], uint32(len(chunks[0])+4))
	return data
}

func pt36TestModule() []byte {
	data := make([]byte, 1084+1024+64)
	copy(data, "Inner song")
	copy(data[42:], []byte{0, 32, 0, 64, 0, 0, 0, 8})
	data[950], data[951] = 1, 0x7f
	copy(data[1080:], "PATT")
	copy(data[1084:], []byte{1, 0xac, 0x1f, 3})
	for index := range 64 {
		data[1084+1024+index] = byte(64 + index)
	}

	return data
}

func TestPT36Wrapper(t *testing.T) {
	info := make([]byte, 64)
	copy(info, "ProTracker wrapper title\x00unused")
	copy(info[38:], []byte{0, 32, 0, 150, 1, 0})
	inner := pt36TestModule()
	copy(inner[1084+16:], []byte{0, 0, 8, 0x80, 0, 0, 0x0e, 0x8f})
	data := pt36TestWrapper(
		pt36TestChunk("JUNK", []byte("PTDT!")),
		pt36TestChunk("PTDT", inner),
		pt36TestChunk("SKIP", nil),
		pt36TestChunk("INFO", info))
	loaded, err := PT36(bytes.NewReader(data), nil)
	if err != nil {
		t.Fatal(err)
	}

	song := loaded.(*layout.Song)
	if song.Name != "ProTracker wrapper title" || song.InitialBPM != 150 || song.InitialTempo != 6 || song.SampleMix.PreAmp != 0.25 || song.MixingVolume != 32 {
		t.Fatal("PT36 INFO after PTDT was not applied")
	}

	first := song.Patterns[0][0].(layout.Row)[0]
	pcm := song.Instruments[0].Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
	if _, wrapped := pcm.SustainLoop.CalcPos(16, 64); wrapped || first.MODPeriod != 428 || first.Instrument != 1 || !song.ChannelSettings[0].Memory.IsProTracker() {
		t.Fatal("incorrect inner PATT events or ProTracker one-shot loop")
	}

	pan := song.Patterns[0][1].(layout.Row)
	if pan[0].HasCommand() || pan[1].HasCommand() || pan[0].MODEffect != 0x880 || pan[1].MODEffect != 0xe8f {
		t.Fatal("PT36 should preserve but ignore panning commands")
	}

	if frames := amfPlayRow(t, song, 3); frames != 2400 {
		t.Fatalf("PT36 CIA row rendered %d frames", frames)
	}

	for _, marker := range []string{"PATT", "M.K."} {
		copy(inner[1080:], marker)
		if _, err := PT36(bytes.NewReader(inner), nil); err == nil {
			t.Fatalf("accepted unwrapped %s", marker)
		}
	}

	control, err := MOD(bytes.NewReader(inner), nil)
	if err != nil || control.(*layout.Song).Patterns[0][0].(layout.Row)[0] != first {
		t.Fatal("PTDT does not match ordinary MOD events")
	}
}

func TestPT36VBlank(t *testing.T) {
	inner := pt36TestModule()
	inner[1087] = 0x20
	module := pt36TestChunk("PTDT", inner)
	info := make([]byte, 64)
	copy(info[38:], []byte{0, 100, 0, 160, 0, 0})
	loaded, err := PT36(bytes.NewReader(pt36TestWrapper(module, pt36TestChunk("INFO", info))), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song)
	cell := data.Patterns[0][0].(layout.Row)[0]
	if data.Name != "Inner song" || data.InitialBPM != 125 || data.SampleMix.PreAmp != 0.5 || cell.MODEffect != 0xf20 || cell.Command != 'A'-'@' {
		t.Fatal("VBlank did not preserve the initial BPM and map F20 to speed")
	}

	if frames := amfPlayRow(t, data, 32); frames != 32*960 {
		t.Fatalf("VBlank row rendered %d frames", frames)
	}

	plain, err := PT36(bytes.NewReader(pt36TestWrapper(module)), nil)
	if err != nil || plain.(*layout.Song).Patterns[0][0].(layout.Row)[0].Command != channel.MODDeferredTempoCommand {
		t.Fatal("missing INFO must leave normal ProTracker tempo effects intact")
	}
}

func TestPT36UnusedPattern(t *testing.T) {
	for _, overflow := range []int{0, 65536} {
		inner := pt36TestModule()
		inner[951] = 0
		copy(inner[1080:], "M.K.")
		binary.BigEndian.PutUint16(inner[42:], uint16((64+overflow)/2))
		unused := make([]byte, 1024)
		copy(unused, []byte{1, 0x40, 0x10, 0})
		inner = append(inner[:1084+1024], append(unused, inner[1084+1024:]...)...)
		raw := pt36TestWrapper(pt36TestChunk("PTDT", inner))
		raw = append(raw, make([]byte, overflow)...)

		loaded, err := PT36(bytes.NewReader(raw), nil)
		if err != nil {
			t.Fatal(err)
		}

		data := loaded.(*layout.Song)
		if data.NumChannels != 4 || len(data.Patterns) != 2 || data.Patterns[1][0].(layout.Row)[0].MODPeriod != 320 {
			t.Fatalf("overflow %d: lost four-channel PTDT layout (%d channels, %d patterns)",
				overflow, data.NumChannels, len(data.Patterns))
		}
	}
}

func TestPT36LargeSample(t *testing.T) {
	inner := pt36TestModule()
	binary.BigEndian.PutUint16(inner[42:], 0x8020)
	raw := pt36TestWrapper(pt36TestChunk("PTDT", inner))
	raw = append(raw, make([]byte, 65536)...)
	loaded, err := PT36(bytes.NewReader(raw), nil)
	if err != nil {
		t.Fatal(err)
	}

	pcm := loaded.(*layout.Song).Instruments[0].Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
	if pcm.Sample.Length() != 65536+64 {
		t.Fatal("short PTDT size truncated a large sample")
	}

	if _, err := PT36(bytes.NewReader(raw[:len(raw)-1]), nil); err == nil {
		t.Fatal("accepted a partial large sample")
	}
}

func TestPT36Malformed(t *testing.T) {
	module := pt36TestChunk("PTDT", pt36TestModule())
	unknown := pt36TestChunk("TEST", []byte{1, 2})
	raw := pt36TestWrapper(module)
	for _, bad := range [][]byte{
		raw[:11], raw[:19], raw[:len(raw)-1], pt36TestWrapper(unknown),
		pt36TestWrapper(module, module), pt36TestWrapper(module, pt36TestChunk("INFO", make([]byte, 63))),
		pt36TestWrapper(pt36TestChunk("PTDT", pt36TestModule()[:1083]), unknown),
	} {
		if _, err := PT36(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("accepted invalid PT36 wrapper of length %d", len(bad))
		}
	}

	for offset, value := range map[int]uint32{0: 0, 4: pt36MaxBytes + 1, 8: 0, 16: 11, 20 + 1080: 0} {
		bad := bytes.Clone(raw)
		binary.BigEndian.PutUint32(bad[offset:], value)
		if _, err := PT36(bytes.NewReader(bad), nil); err == nil {
			t.Errorf("accepted invalid PT36 field at %d", offset)
		}
	}

	bad := pt36TestWrapper(unknown, module)
	binary.BigEndian.PutUint32(bad[12+len(unknown)+4:], 0xffffffff)
	if _, err := PT36(bytes.NewReader(bad), nil); err == nil {
		t.Fatal("accepted oversized PTDT")
	}
}
