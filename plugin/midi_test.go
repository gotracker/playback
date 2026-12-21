package plugin

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/gotracker/playback/filter"
)

type midiSink struct {
	testVST
	config MIDIConfig
	output []MIDIEvent
}

func (sink *midiSink) ResolveMIDI(config MIDIConfig) (func() (MIDIEndpoint, error), bool) {
	sink.config = config
	return func() (MIDIEndpoint, error) {
		sink.log = append(sink.log, "open")
		return sink, nil
	}, !sink.denied
}

func (sink *midiSink) ProcessMIDI(events []MIDIEvent, frames, rate int, send func(MIDIEvent)) error {
	for _, event := range events {
		event.SysEx = bytes.Clone(event.SysEx)
		sink.output = append(sink.output, event)
	}

	send(MIDIEvent{SysEx: []byte{0xf0, 0x7d, 42, 0xf7}})
	return nil
}

func TestMIDIInputOutputSysEx(t *testing.T) {
	var chunk bytes.Buffer
	chunk.WriteString("fEvN")
	for _, item := range []any{
		[8]uint32{2, 1, 0, MIDINoDevice, 0, 7, 3, 0x36},
		[]byte("out"),
		float64(0.25),
		uint32(4),
		[]byte("Port"),
		[2]uint32{0xffffffff, 7},
		[]byte{0xc0, 1, 0xf0, 0x7d, 0, 1, 0xf7},
		[2]uint32{42, 5},
		[]byte("F07Dz"),
		[2]uint32{},
	} {
		if err := binary.Write(&chunk, binary.LittleEndian, item); err != nil {
			t.Fatal(err)
		}
	}

	saved := &filter.SavedPlugin{Data: chunk.Bytes()}
	copy(saved.Type[:], "PtsV")
	copy(saved.Unique[:], "DIMM")
	sink := &midiSink{}
	sink.denied = true
	if OpenMIDI(nil, saved) != nil || OpenMIDI(sink, saved) != nil || len(sink.log) != 0 {
		t.Fatal("device opened without approval")
	}

	sink.denied = false
	device := OpenMIDI(sink, saved)
	if device == nil || sink.config.Output != (MIDIPort{7, "out", "Port"}) || sink.config.Latency != 0.25 || sink.config.SendTiming || !device.SetParameter(42, 0.5) {
		t.Fatal(sink.config)
	}

	target := &midiDevice{output: MIDIInternal}
	for range 2 {
		device.Process(nil, nil, Context{Target: target})
	}

	if len(sink.output) != 3 || sink.output[0].Short != [3]byte{0xc0, 1} || !bytes.Equal(sink.output[1].SysEx, []byte{0xf0, 0x7d, 0, 1, 0xf7}) || !bytes.Equal(sink.output[2].SysEx, []byte{0xf0, 0x7d, 64, 0xf7}) || len(target.events) != 2 || !bytes.Equal(target.events[0].SysEx, []byte{0xf0, 0x7d, 42, 0xf7}) {
		t.Fatal(sink.output, target.events)
	}

	closer := device.(interface{ Close() error })
	closer.Close()
	closer.Close()
	if !slices.Equal(sink.log, []string{"open", "close"}) {
		t.Fatal(sink.log)
	}

	for _, flags := range []byte{0x36, 0x76} {
		saved.Data[32] = flags
		sink := &midiSink{}
		device := OpenMIDI(sink, saved).(*midiDevice)
		for _, change := range []Transition{Start, Steady, Resume} {
			device.SetTransport(Transport{Transition: change})
			device.Process(nil, nil, Context{})
		}

		if len(sink.output) != 2+int(flags>>6)*2 {
			t.Fatal(flags, sink.output)
		}

		device.Close()
	}

	binary.LittleEndian.PutUint32(saved.Data[24:], MIDIInternal)
	internal := OpenMIDI(nil, saved)
	if internal == nil {
		t.Fatal("internal route required hardware")
	}

	target.events = nil
	internal.Process(nil, nil, Context{Target: target})
	if len(target.events) != 2 || !bytes.Equal(target.events[1].SysEx, sink.output[1].SysEx) {
		t.Fatal(target.events)
	}

	saved.Data = saved.Data[:len(saved.Data)-9]
	if OpenMIDI(sink, saved) != nil {
		t.Fatal("accepted a truncated device macro")
	}
}
