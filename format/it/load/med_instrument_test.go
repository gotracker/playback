package load

import (
	"bytes"
	"testing"

	itPanning "github.com/gotracker/playback/format/it/panning"
	itVolume "github.com/gotracker/playback/format/it/volume"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/voice/loop"
)

func TestMEDOctaveInstruments(t *testing.T) {
	for kind, count := range []int{1, 5, 3, 2, 4, 6, 7, 1} {
		var bank []byte
		for octave := range count {
			bank = append(bank, bytes.Repeat([]byte{byte(16 * (octave + 1))}, 16<<octave)...)
		}

		data := medTestBank(medTestNotes(1), kind, bank)
		loaded, err := MED(bytes.NewReader(data), nil)
		if err != nil {
			t.Fatal(err)
		}

		inst, pitch := loaded.GetInstrument(1, 60)
		wantPitch := 60
		if kind == 7 {
			wantPitch = 36
		}

		if inst == nil || int(pitch) != wantPitch {
			t.Fatalf("octave type %d: wrong pitch %d",
				kind,
				pitch)
		}

		band := [...]int{0, 3, 2, 1, 3, 4, 5, 0}
		_, slot := inst.GetID().GetIndexAndSample()
		if slot != band[kind] || medRender(t, loaded, 2)[1][900][0] <= 0 {
			t.Errorf("octave type %d: silent or wrong band %d",
				kind,
				slot)
		}
	}

	bank := append(bytes.Repeat([]byte{192}, 16), bytes.Repeat([]byte{64}, 32)...)
	data := medTestSong(nil, 1, "Octaves")
	data = medTestBlock(data, 0, 0, 1, 2, 13, 1, 0, 0, 25, 1, 0, 0)
	loaded, err := MED(bytes.NewReader(medTestBank(data, 3, bank)), nil)
	if err != nil {
		t.Fatal(err)
	}

	audio := medRender(t, loaded, 4)
	if audio[1][900][0] <= 0 || audio[3][900][0] >= 0 {
		t.Fatal("two-octave instrument did not switch samples")
	}
}

func TestMEDStereoDelta(t *testing.T) {
	data := medTestNotes(3)
	medTestOffset(data, 556+20, len(data))
	data = append(data, 0, 0, 0, 0)
	medTestOffset(data, 840+4, len(data))
	medTestWord(data, 840+8, 1)
	medTestWord(data, 840+10, 18)
	ext := make([]byte, 18)
	ext[0], ext[1], ext[3], ext[5] = 3, 32, 1, 9
	medTestOffset(ext, 10, 1)
	medTestOffset(ext, 14, 12)
	data = append(data, ext...)
	medTestOffset(data, 840+20, len(data))
	medTestWord(data, 840+24, 1)
	medTestWord(data, 840+26, 5)
	data = append(data, "Split"...)
	planes := make([]byte, 64)
	planes[0], planes[1], planes[32], planes[33] = 0x40, 1, 0xc0, 2
	data = medTestBank(data, 0x70, planes)
	loaded, err := MED(bytes.NewReader(data), nil)
	if err != nil {
		t.Fatal(err)
	}

	mapped, _ := loaded.GetInstrument(1, 36)
	inst := mapped.(*instrument.Instrument[period.Hertz, itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
	pcm := inst.Inst.(*instrument.PCM[itVolume.FineVolume, itVolume.Volume, itPanning.Panning])
	begin, end, looping := pcm.PlaybackBounds()
	_, pingPong := pcm.Loop.(*loop.PingPong)
	if inst.Static.Name != "Split" || inst.SampleRate != 8424 || !pingPong || !looping || begin != 1 || end != 13 {
		t.Fatalf("incorrect extended sample %q %g Hz, loop %d..%d",
			inst.Static.Name,
			inst.SampleRate,
			begin,
			end)
	}

	if !pcm.VolEnv.Enabled || len(pcm.VolEnv.Values) != 3 || pcm.VolEnv.Values[1].Pos != 2 || pcm.VolEnv.Values[2].Pos != 5 {
		t.Fatalf("unexpected hold/decay: %+v", pcm.VolEnv)
	}

	pcm.Sample.Seek(0)
	for frame := range 16 {
		value, err := pcm.Sample.Read()
		if err != nil || value.Channels != 2 || value.Get(0) != 16385.0/32768 || value.Get(1) != -16382.0/32768 {
			t.Fatalf("frame %d: incorrect stereo predictor %v (%v)",
				frame,
				value,
				err)
		}
	}

	pcm.Sample.Seek(0)
	frame := medRender(t, loaded, 2)[1][900]
	if frame[0] <= 0 || frame[1] >= 0 {
		t.Fatalf("stereo instrument lost channel polarity: %v", frame)
	}
}
