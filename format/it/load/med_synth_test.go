package load

import (
	"bytes"
	"testing"
)

func medTestSynth(kind int, volume, wave []byte) []byte {
	data := medTestBank(medTestNotes(1), kind, make([]byte, 272))
	base := len(data) - 272
	medTestWord(data, base+8, len(volume))
	medTestWord(data, base+10, len(wave))
	data[base+12], data[base+13] = 1, 1
	medTestWord(data, base+14, 2)
	copy(data[base+16:], volume)
	copy(data[base+144:], wave)
	data = append(data, make([]byte, 8)...)
	for number, value := range []byte{64, 192} {
		medTestOffset(data, base+272+4*number, len(data)-base+6)
		if kind == -2 && number == 0 {
			data = append(data, 0, 0, 0, 16, 0, 0)
		} else {
			data = append(data, 0, 8)
		}

		data = append(data, bytes.Repeat([]byte{value}, 16)...)
	}

	medTestOffset(data, 4, len(data))
	return data
}

func TestMEDSynthInstruments(t *testing.T) {
	for kind, want := range map[int]int{-1: 36, -2: 60} {
		data := medTestSynth(kind, []byte{64, 255}, []byte{0, 255})
		loaded, err := MED(bytes.NewBuffer(data), nil)
		if err != nil {
			t.Fatal(err)
		}

		inst, pitch := loaded.GetInstrument(1, 60)
		if inst == nil || int(pitch) != want || medRender(t, loaded, 2)[1][900][0] <= 0 {
			t.Errorf("instrument %d: missing loop or wrong pitch %d",
				kind,
				pitch)
		}

		if _, err := MED(bytes.NewReader(data[:len(data)-1]), nil); err == nil {
			t.Error("truncated second waveform accepted")
		}
	}
}

func TestMEDSynthPrograms(t *testing.T) {
	for _, kind := range []int{-1, -2} {
		data := medTestSynth(kind, []byte{64, 32, 0xf1, 1, 0, 255}, []byte{0, 1, 0xfe, 0})
		loaded, err := MED(bytes.NewReader(data), nil)
		if err != nil {
			t.Fatal(err)
		}

		for range 2 {
			audio := medRender(t, loaded, 4)
			first, second := audio[0][900][0], audio[1][900][0]
			third, last := audio[2][700][0], audio[3][700][0]
			if first <= 0 || second >= 0 || -second*2 != first || third != -second || last != 0 {
				t.Fatalf("kind %d: waveform and level sequence %g %g %g %g",
					kind,
					first,
					second,
					third,
					last)
			}
		}
	}

	data := medTestSynth(-1, []byte{0xfe, 0}, []byte{0xfe, 0})
	loaded, err := MED(bytes.NewReader(data), nil)
	if err != nil {
		t.Fatal(err)
	}

	medRender(t, loaded, 2)
}
