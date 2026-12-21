package plugin

import (
	"errors"
	"slices"
	"testing"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/mixing"
)

type testVST struct {
	info           VST2Info
	identity       VST2Identity
	log            []string
	values         []float32
	program        int
	failed, denied bool
}

func (host *testVST) ResolveVST2(id VST2Identity) (func() (VST2Instance, error), bool) {
	host.identity = id
	return func() (VST2Instance, error) {
		host.log = append(host.log, "open")
		return host, nil
	}, !host.denied
}

func (host *testVST) Info() VST2Info { return host.info }

func (host *testVST) SetProgram(index int) error {
	host.log = append(host.log, "program")
	host.program = index
	return nil
}

func (host *testVST) SetChunk(data []byte, bank bool) error {
	if bank {
		host.log = append(host.log, "bank")
	} else {
		host.log = append(host.log, "preset")
	}

	host.log = append(host.log, string(data))
	return nil
}

func (host *testVST) SetParameter(index int, value float32) error {
	host.values = append(host.values, value)
	return nil
}

func (host *testVST) Events(messages [][3]byte) error {
	if !slices.Equal(messages, [][3]byte{{0x80, 42, 0}, {0x90, 43, 100}}) {
		return errors.New("events out of order")
	}

	host.log = append(host.log, "events")
	return nil
}

func (host *testVST) Process(inputs, outputs [][]float32, frames, rate int, send func([3]byte)) error {
	host.log = append(host.log, "audio")
	if host.failed || frames != 1 || rate != 48000 || len(inputs) == 1 && inputs[0][0] != 0.25 {
		return errors.New("process failed")
	}

	for index, channel := range outputs {
		channel[0] = float32(index + 1)
	}

	send([3]byte{0xb1, 1, 64})
	return nil
}

func (host *testVST) Close() error {
	host.log = append(host.log, "close")
	return nil
}

func TestVST2Restore(t *testing.T) {
	saved := savedDMO(7, 0.25, 0.75)
	copy(saved.Type[:], "PtsV")
	saved.Shell = 37
	copy(saved.Library[:], "Caf\xe9\x80")
	host := &testVST{
		info: VST2Info{
			Parameters: 2,
			Programs:   3,
			Instrument: true,
		},
		denied: true,
	}

	mix := filter.SlotMix{Flags: 8}
	if OpenVST2(host, saved, &mix) != nil || len(host.log) != 0 || host.identity.Shell != 37 || host.identity.Library != "Caf\u00e9\u20ac" {
		t.Fatal(host.identity, host.log)
	}

	host.denied = false
	adapter := OpenVST2(host, saved, &mix)
	if !slices.Equal(host.values, []float32{0.25, 0.75}) || mix.Mode != 6 || mix.Flags != 0 {
		t.Fatal(host.values, mix)
	}

	adapter.Close()
	saved.Version = 0x01320011
	copy(saved.Library[:], "Caf\xc3\xa9")
	saved.Data = []byte("fEvNstate")
	for _, program := range []int32{-1, 3, 2} {
		host.log = nil
		saved.Program = program
		mix = filter.SlotMix{Flags: 8}
		adapter = OpenVST2(host, saved, &mix)
		adapter.Close()
		adapter.Close()
		want := []string{"open", "preset", "state", "close"}
		if program == 2 {
			want = []string{"open", "bank", "state", "program", "close"}
			if host.program != 2 {
				t.Fatal(host.program)
			}
		}

		if !slices.Equal(host.log, want) || mix.Mode != 0 || mix.Flags != 8 || host.identity.Library != "Caf\u00e9" {
			t.Fatal(host.log, mix, host.identity)
		}
	}
}

func TestVST2Channels(t *testing.T) {
	saved := savedDMO(7)
	copy(saved.Type[:], "PtsV")
	for outputs, want := range map[int]mixing.StereoFrame{0: {}, 1: {1, 1}, 2: {1, 2}, 4: {4, 6}, 5: {6.5, 8.5}} {
		host := &testVST{
			info: VST2Info{
				Inputs:  outputs % 3,
				Outputs: outputs,
			},
		}

		adapter := OpenVST2(host, saved, &filter.SlotMix{})
		adapter.SendMIDI([3]byte{0x90, 43, 100})
		adapter.SendMIDI([3]byte{0x80, 42, 0})
		input, output := []mixing.StereoFrame{{1, -0.5}}, make([]mixing.StereoFrame, 1)
		target := &controlTarget{}
		context := Context{Rate: 48000, Target: target}
		adapter.Process(input, output, context)
		if !slices.Equal(host.log, []string{"open", "events", "audio"}) || output[0] != want || !slices.Equal(target.messages, [][3]byte{{0xb1, 1, 64}}) {
			t.Fatal(host.log, output, target.messages)
		}

		host.failed = true
		adapter.Process(input, output, context)
		adapter.Process(input, output, context)
		if !adapter.Bypassed() || len(host.log) != 4 || output[0] != input[0] {
			t.Fatal("processor was not bypassed")
		}

		adapter.Close()
	}
}
