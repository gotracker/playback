package plugin

import "math"

type Transition uint8

const (
	Steady Transition = iota
	Start
	Pause
	Resume
	Seek
	Stop
	End
)

type Transport struct {
	Frame, AudibleFrame    int64
	Rate, Frames           int
	Tempo, PPQ, Bar        float64
	Numerator, Denominator int
	Playing                bool
	Draining               bool
	Transition             Transition
}

func (position Transport) DelayFrames(offset int, latencySeconds float64) int64 {
	return max(0, position.Frame-position.AudibleFrame+int64(offset)+int64(math.Round(latencySeconds*float64(position.Rate))))
}

type TransportReceiver interface {
	SetTransport(Transport)
}

type EventTarget interface {
	SendEvent(MIDIEvent)
}

func (adapter *VST2) SetTransport(position Transport) {
	if receiver, ok := adapter.instance.(TransportReceiver); ok && !adapter.failed {
		receiver.SetTransport(position)
	}
}

func (device *midiDevice) SetTransport(position Transport) {
	if position.Transition == Resume && len(device.resumeDump) != 0 {
		pending := device.events
		device.events = nil
		device.queue(device.resumeDump)
		device.events = append(device.events, pending...)
	}

	if receiver, ok := device.endpoint.(TransportReceiver); ok && !device.failed {
		receiver.SetTransport(position)
	}
}
