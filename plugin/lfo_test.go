package plugin

import (
	"encoding/binary"
	"math"
	"slices"
	"testing"

	"github.com/gotracker/playback/mixing"
)

type controlTarget struct {
	index    int
	values   []float32
	messages [][3]byte
}

func (target *controlTarget) SetParameter(index int, value float32) bool {
	target.index = index
	target.values = append(target.values, value)
	return true
}

func (target *controlTarget) SendMIDI(message [3]byte) {
	target.messages = append(target.messages, message)
}

func TestLFOFollowTempo(t *testing.T) {
	control := newLFO(nil)
	control.SetParameter(3, 1)
	context := Context{Rate: 8000, BPM: 114, ExternalBPM: 113.75}
	block := make([]mixing.StereoFrame, 2000)
	control.Process(block, block, context)
	if want := 0.25 * 113.75 / 120; math.Abs(control.phase-want) > 1e-12 {
		t.Fatalf("fractional clock: phase %g, want %g",
			control.phase,
			want)
	}
}

func TestLFO(t *testing.T) {
	saved := savedDMO(0)
	copy(saved.Type[:], "OMPT")
	copy(saved.Unique[:], "LFO ")
	state := make([]byte, 33)
	copy(state, "LFO ")
	for index, value := range []float32{0.5, 0.5, 0.290241} {
		binary.LittleEndian.PutUint32(state[8+index*4:], math.Float32bits(value))
	}

	state[24], state[25], state[28] = 7, 3, 1
	input, output := make([]mixing.StereoFrame, 2000), make([]mixing.StereoFrame, 2000)
	input[17] = mixing.StereoFrame{0.2, -0.3}
	target := &controlTarget{}
	context := Context{Rate: 8000, BPM: 120, Target: target}
	for wave, want := range []float32{1, 0.5, 0.25, 0, 0.25, 0.3017578125} {
		state[20] = byte(wave)
		saved.Data = state[:29]
		control := NewBuiltin(saved).(*lfo)
		control.held, control.next = -0.5, 0.5
		control.Process(input, output, context)
		control.Process(input, output, context)
		if got := target.values[len(target.values)-1]; got != want || target.index != 775 || !slices.Equal(input, output) {
			t.Fatalf("wave %d: %v",
				wave,
				got)
		}

		control.SetParameter(8, 0)
		if control.phase != 0 || control.held != 0.5 {
			t.Fatal("phase reset")
		}

		control.SetParameter(6, 1)
		control.Process(input, output, context)
		if control.phase != 0 || len(target.values) != 2*(wave+1) {
			t.Fatal("bypassed LFO advanced")
		}
	}

	state[20], state[29], state[31], state[32] = 2, 1, 1, 1
	control := newLFO(state)
	context.BPM = 240
	for range 5 {
		control.Process(input, output, context)
	}

	if !slices.Equal(target.messages, [][3]byte{{0xb3, 7, 127}, {0xb3, 7, 64}, {0xb3, 7, 0}}) {
		t.Fatalf("CC %v",
			target.messages)
	}
}
