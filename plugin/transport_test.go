package plugin

import (
	"slices"
	"testing"

	"github.com/gotracker/playback/mixing"
)

type timedVST struct {
	VST2Instance
	position      Transport
	events        []MIDIEvent
	frameAtEvents int64
}

func (host *timedVST) SetTransport(position Transport) { host.position = position }

func (host *timedVST) MIDIEvents(events []MIDIEvent) error {
	host.events = slices.Clone(events)
	host.frameAtEvents = host.position.Frame
	return nil
}

func (host *timedVST) ProcessMIDI(inputs, outputs [][]float32, frames, rate int, send func(MIDIEvent)) error {
	for _, event := range host.events {
		send(event)
	}

	return nil
}

func TestTransportEvents(t *testing.T) {
	host := &timedVST{}
	adapter := &VST2{instance: host, midi: host}
	next := &midiDevice{output: MIDIInternal}
	position := Transport{Frame: 2000, AudibleFrame: 1800, Rate: 48000, Frames: 128, Tempo: 120, Playing: true}
	adapter.SetTransport(position)
	adapter.SendEvent(MIDIEvent{Short: [3]byte{0x90, 60, 64}, Offset: 16})
	adapter.SendEvent(MIDIEvent{Short: [3]byte{0x80, 60, 0}, Offset: 32})
	adapter.SendEvent(MIDIEvent{Short: [3]byte{0x80, 61, 0}, Offset: 16})
	adapter.SendEvent(MIDIEvent{SysEx: []byte{0xf0, 1, 0xf7}, Offset: 24})
	block := make([]mixing.StereoFrame, 128)
	adapter.Process(block, block, Context{Target: next, Rate: 48000})
	if host.frameAtEvents != position.Frame || host.position != position || len(next.events) != 4 || next.events[0].Short[1] != 61 || next.events[1].Offset != 16 || next.events[2].Offset != 24 || next.events[3].Offset != 32 {
		t.Fatalf("transport %+v events %+v",
			host.position,
			next.events)
	}

	if position.DelayFrames(16, 0.001) != 264 || position.DelayFrames(16, -0.1) != 0 {
		t.Fatal("queued audio or port latency ignored")
	}
}
