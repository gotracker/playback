package load

import (
	"encoding/binary"
	"testing"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/voice/loop"
)

func dbmInstrument(name string, slot, level uint16, rate uint32, pan int16, loopFlags uint16) []byte {
	data := make([]byte, 50)
	copy(data, name)
	binary.BigEndian.PutUint16(data[30:], slot)
	binary.BigEndian.PutUint16(data[32:], level)
	binary.BigEndian.PutUint32(data[34:], rate)
	binary.BigEndian.PutUint32(data[38:], 1)
	binary.BigEndian.PutUint32(data[42:], 3)
	binary.BigEndian.PutUint16(data[46:], uint16(pan))
	binary.BigEndian.PutUint16(data[48:], loopFlags)
	return data
}

func dbmCurve(number byte, values ...int16) []byte {
	data := make([]byte, 138)
	copy(data, []byte{0, 1, 0, number, 15, byte(len(values) - 1), 2, 0, 2, 1})
	for node, value := range values {
		binary.BigEndian.PutUint16(data[10+4*node:], uint16(node*8))
		binary.BigEndian.PutUint16(data[12+4*node:], uint16(value))
	}

	return data
}

func dbmWave(flags uint32, frames uint32, pcm ...byte) []byte {
	header := binary.BigEndian.AppendUint32(nil, flags)
	header = binary.BigEndian.AppendUint32(header, frames)
	return append(header, pcm...)
}

func TestDBMSharedSample(t *testing.T) {
	for _, version := range []byte{2, 3} {
		pan := dbmCurve(2, 0, 32, 64)
		if version == 3 {
			pan = dbmCurve(2, -128, 0, 128)
		}

		chunks := map[string][]byte{
			"SMPL": dbmWave(2, 4, 0xc0, 0, 0xc0, 0, 0xc0, 0, 0xc0, 0),
			"INST": append(dbmInstrument("First", 1, 32, 8363, -96, 1), dbmInstrument("Second", 1, 64, 16726, 80, 2)...),
			"VENV": dbmCurve(1, 64, 48, 0),
			"PENV": pan,
		}
		data, err := newMDLDBMSong(&itfile.File{}, 2, nil)
		if err != nil {
			t.Fatal(err)
		}

		if err := loadDBMInstruments(data, nil, chunks, version, 2, 1); err != nil {
			t.Fatal(err)
		}

		for index, inst := range data.Instruments {
			mapped, key := data.GetInstrument(index+1, 71)
			voice := inst.Inst.(*amsPCM)
			_, pingPong := voice.Loop.(*loop.PingPong)
			pos, enabled := voice.Panning.Get()
			frame, err := voice.Sample.Read()
			if err != nil || mapped != inst || key != 71 || frame.Get(0) != -0.5 || int(inst.SampleRate) != 8303*(index+1) || int(inst.Static.Volume) != 32*(index+1) || !enabled || int(pos) != 32+176*index || pingPong != (index == 1) {
				t.Fatalf("shared sample mapping %d is incorrect", index)
			}
		}

		first := data.Instruments[0].Inst.(*amsPCM)
		second := data.Instruments[1].Inst.(*amsPCM)
		sustain, ok := first.VolEnv.Sustain.(*loop.Normal)
		if !ok || sustain.Begin != 8 || !first.VolEnv.Loop.Enabled() || !first.VolEnv.Enabled || first.VolEnv.Values[1].Y != 48 || first.PanEnv.Enabled || second.VolEnv.Enabled || !second.PanEnv.Enabled || second.PanEnv.Values[0].Y != 0 || second.PanEnv.Values[1].Y != 128 || second.PanEnv.Values[2].Y != 256 {
			t.Fatalf("incorrect envelopes for DBM %d", version)
		}
	}
}
