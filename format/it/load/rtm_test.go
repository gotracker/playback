package load

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
)

func rtmFixture() []byte {
	var raw []byte
	object := func(tag, name string, size int) []byte {
		start := len(raw)
		raw = append(raw, make([]byte, 42+size)...)
		header := raw[start:]
		copy(header, tag+" "+name)
		header[37], header[38], header[39] = 0x1a, 0x12, 1
		binary.LittleEndian.PutUint16(header[40:], uint16(size))
		return header[42:]
	}

	header := object("RTMM", "", 130)
	header[52], header[54], header[55], header[56], header[58] = 3, 2, 1, 1, 1
	header[60], header[61], header[62], header[94] = 6, 125, 224, 34
	copy(header[98:], "Keyboard")
	raw = append(raw, make([]byte, 34)...)
	pattern := object("RTND", "Verse", 9)
	packed := []byte{0x7f, 1, 48, 1, 12, 64, 40, 2, 0, 1, 0, 6, 49, 1, 0, 3, 1, 0xfe, 0}
	pattern[0], pattern[2], pattern[3], pattern[5] = 1, 2, 3, byte(len(packed))
	raw = append(raw, packed...)
	inst := object("RTIN", "Split", 341)
	inst[0], inst[1], inst[3+61], inst[3+119] = 2, 1, 1, 1
	for _, offset := range []int{123, 225} {
		curve := inst[offset:]
		curve[0], curve[9], curve[97], curve[99], curve[100] = 2, 1, 1, 1, 7
	}

	inst[123+5], inst[123+13] = 64, 32
	binary.LittleEndian.PutUint32(inst[225+5:], 0xfffffff0)
	inst[225+13], inst[332] = 16, 1
	for slot, pcm := range [][]byte{{64, 0, 0, 0}, {0, 192, 0, 0, 0, 0, 0, 0}} {
		sample := object("RTSM", "pulse", 26)
		sample[0], sample[2], sample[3] = byte(4+2*slot), 64, 64
		sample[4], sample[8], sample[16] = byte(len(pcm)), byte(slot+1), byte(len(pcm))
		binary.LittleEndian.PutUint32(sample[20:], 6000)
		sample[24] = 36
		raw = append(raw, pcm...)
	}

	return raw
}

func TestRTMPlayback(t *testing.T) {
	loaded, err := RTM(bytes.NewReader(rtmFixture()), nil)
	if err != nil {
		t.Fatal(err)
	}

	data := loaded.(*layout.Song[period.Hertz])
	if data.Name != "Keyboard" || len(data.ChannelSettings) != 2 || data.ChannelSettings[0].InitialPanning != 64 || len(data.Instruments) != 2 {
		t.Fatal("incorrect RTMM song settings")
	}

	for key, slot := range map[note.Semitone]int{0: 0, 60: 0, 61: 1, 119: 1} {
		inst, _ := data.GetInstrument(1, key)
		if inst != data.Instruments[slot] {
			t.Fatalf("wrong sample for key %d", key)
		}
	}

	for _, inst := range data.Instruments {
		voice := inst.Inst.(*amsPCM)
		start, end, loop := voice.PlaybackBounds()
		if inst.Static.Name != "Split" || inst.SampleRate != 12000 || !loop || start != 0 || end != 4 || voice.Sample.Length() != 4 || !voice.VolEnv.Enabled || !voice.VolEnv.Sustain.Enabled() || !voice.PanEnv.Loop.Enabled() || voice.VolEnv.Values[1].Y != 32 || voice.PanEnv.Values[0].Y != 64 || voice.PanEnv.Values[1].Y != 192 {
			t.Fatal("incorrect RTIN envelopes, sample tuning or RTSM loop units")
		}
	}

	const frames = 960
	audio := renderMDLDBM(t, loaded, 5)
	if len(audio) != 5*frames || audio[700][0] <= 0 || audio[2*frames+700][0] >= 0 {
		t.Fatal("RTND speed and note map did not switch delta PCM at tick two")
	}

	if audio[frames+700][0] >= audio[700][0] || audio[frames+700][1] <= audio[frames+700][0] {
		t.Fatal("volume and panning envelopes did not move the held note")
	}
}

func TestRTMInvalidObjects(t *testing.T) {
	raw := rtmFixture()
	for _, tag := range []string{"RTMM", "RTND", "RTIN", "RTSM"} {
		start := bytes.Index(raw, []byte(tag))
		for _, offset := range []int{0, 40} {
			bad := bytes.Clone(raw)
			bad[start+offset] = 0
			if _, err := RTM(bytes.NewReader(bad), nil); err == nil {
				t.Fatalf("accepted invalid %s header at %d",
					tag,
					offset)
			}
		}
	}

	for _, size := range []int{41, 140, 193, len(raw) - 1} {
		if _, err := RTM(bytes.NewReader(raw[:size]), nil); err == nil {
			t.Fatalf("accepted RTM truncation at %d", size)
		}
	}
}
