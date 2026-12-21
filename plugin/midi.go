package plugin

import (
	"bytes"
	"encoding/binary"
	"math"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/internal/midi"
	"github.com/gotracker/playback/mixing"
)

const (
	MIDINoDevice uint32 = 0xffffffff
	MIDIInternal uint32 = 0xfffffffe
)

type MIDIPort struct {
	ID                 uint32
	Name, FriendlyName string
}

type MIDIConfig struct {
	Input, Output MIDIPort
	Program       string
	Latency       float64
	SendTiming    bool
	InitialDump   []byte
	AlwaysSend    bool
}

type MIDIHost interface {
	ResolveMIDI(MIDIConfig) (factory func() (MIDIEndpoint, error), approved bool)
}

type MIDIEndpoint interface {
	ProcessMIDI(events []MIDIEvent, frames, rate int, send func(MIDIEvent)) error
	Close() error
}

type midiDevice struct {
	resumeDump []byte
	endpoint   MIDIEndpoint
	macros     map[int][]byte
	events     []MIDIEvent
	output     uint32
	failed     bool
}

func midiConfig(data []byte) (MIDIConfig, map[int][]byte, bool) {
	var config MIDIConfig
	reader := bytes.NewBuffer(data)
	var header [9]uint32
	if binary.Read(reader, binary.LittleEndian, &header) != nil || string(data[:4]) != "fEvN" || header[1] > 2 || header[2] == 0 {
		return config, nil, false
	}

	flags := header[8]
	config.Input.ID, config.Output.ID = header[4], header[6]
	config.SendTiming, config.AlwaysSend = flags&4 == 0, flags&0x40 != 0
	readName := func(size uint32, name *string) bool {
		if uint64(size) > uint64(reader.Len()) {
			return false
		}

		raw, _, _ := bytes.Cut(reader.Next(int(size)), []byte{0})
		*name = string(raw)
		return true
	}

	if !readName(header[3], &config.Program) || !readName(header[5], &config.Input.Name) || !readName(header[7], &config.Output.Name) {
		return config, nil, false
	}

	if flags&2 != 0 {
		if binary.Read(reader, binary.LittleEndian, &config.Latency) != nil || math.IsNaN(config.Latency) || math.IsInf(config.Latency, 0) {
			return config, nil, false
		}
	}

	for index, port := range []*MIDIPort{&config.Input, &config.Output} {
		if flags&(8<<index) != 0 {
			var size uint32
			if binary.Read(reader, binary.LittleEndian, &size) != nil || !readName(size, &port.FriendlyName) {
				return config, nil, false
			}
		}
	}

	macros := make(map[int][]byte)
	if flags&0x20 != 0 {
		for reader.Len() != 0 {
			var field [2]uint32
			if binary.Read(reader, binary.LittleEndian, &field) != nil || uint64(field[1]) > uint64(reader.Len()) {
				return config, nil, false
			}

			if field[1] == 0 {
				break
			}

			value := reader.Next(int(field[1]))
			if field[0] == math.MaxUint32 {
				config.InitialDump = bytes.Clone(value)
			} else if field[0] < 1000 {
				macros[int(field[0])] = bytes.Clone(value)
			}
		}
	}

	return config, macros, true
}

func OpenMIDI(host VST2Host, saved *filter.SavedPlugin) Processor {
	resolver, _ := host.(MIDIHost)
	return OpenMIDIRoute(resolver, saved)
}

func SavedMIDIConfig(saved *filter.SavedPlugin) (MIDIConfig, bool) {
	if !IsMIDIIO(saved) {
		return MIDIConfig{}, false
	}

	config, _, valid := midiConfig(saved.Data)
	return config, valid
}

func OpenMIDIRoute(resolver MIDIHost, saved *filter.SavedPlugin) Processor {
	config := MIDIConfig{
		Input: MIDIPort{
			ID: MIDINoDevice,
		},
		SendTiming: true,
	}
	var macros map[int][]byte
	if saved != nil {
		if !IsMIDIIO(saved) {
			return nil
		}

		var ok bool
		config, macros, ok = midiConfig(saved.Data)
		if !ok {
			return nil
		}
	}

	device := &midiDevice{macros: macros, output: config.Output.ID}
	if config.AlwaysSend {
		device.resumeDump = bytes.Clone(config.InitialDump)
	}

	if config.Output.ID != MIDIInternal || config.Input.ID != MIDINoDevice {
		if resolver == nil {
			return nil
		}

		factory, approved := resolver.ResolveMIDI(config)
		if !approved || factory == nil {
			return nil
		}

		endpoint, err := factory()
		if err != nil || endpoint == nil {
			if endpoint != nil {
				endpoint.Close()
			}

			return nil
		}

		device.endpoint = endpoint
	}

	device.queue(config.InitialDump)
	return device
}

func IsMIDIIO(saved *filter.SavedPlugin) bool {
	return saved != nil && string(saved.Type[:]) == "PtsV" && string(saved.Unique[:]) == "DIMM" && saved.Shell == 0
}

func (device *midiDevice) PendingFrames() int { return 0 }
func (device *midiDevice) Bypassed() bool     { return device.failed }
func (device *midiDevice) HasOutput() bool    { return false }

func (device *midiDevice) SetParameter(index int, value float32) bool {
	return device.SetMIDIParameter(index, value, nil)
}

func (device *midiDevice) SetMIDIParameter(index int, value float32, variable func(byte) byte) bool {
	macro, ok := device.macros[index]
	if device.failed || !ok {
		return false
	}

	device.queue(midi.Expand(macro, byte(math.Round(float64(normalized(value)*127))), variable))
	return true
}

func (device *midiDevice) queue(data []byte) {
	midi.Messages(data, func(message []byte) error {
		if message[0] == 0xf0 {
			device.SendSysEx(message)
		} else {
			var short [3]byte
			copy(short[:], message)
			device.SendMIDI(short)
		}

		return nil
	})
}

func (device *midiDevice) SendMIDI(message [3]byte) {
	device.SendEvent(MIDIEvent{Short: message})
}

func (device *midiDevice) SendSysEx(message []byte) {
	if message != nil {
		device.SendEvent(MIDIEvent{SysEx: message})
	}
}

func (device *midiDevice) SendEvent(event MIDIEvent) {
	if device.failed || device.output == MIDINoDevice || event.Offset < 0 {
		return
	}

	if event.SysEx != nil {
		if !validSysEx(event.SysEx) {
			return
		}

		event.SysEx = bytes.Clone(event.SysEx)
	} else if event.Short[0] == 0xf0 {
		return
	}

	device.events = append(device.events, event)
}

func (device *midiDevice) Process(input, output []mixing.StereoFrame, context Context) {
	if device.failed {
		copy(output, input)
		return
	}

	send := func(event MIDIEvent) { event.forward(context.Target) }
	events := device.events
	if device.output == MIDIInternal {
		for _, event := range events {
			send(event)
		}

		events = nil
	}

	if device.endpoint != nil {
		device.failed = device.endpoint.ProcessMIDI(events, len(input), context.Rate, send) != nil
	}

	clear(device.events)
	device.events = device.events[:0]
	if device.failed {
		copy(output, input)
	} else {
		clear(output)
	}
}

func (device *midiDevice) Close() error {
	device.failed, device.events = true, nil
	if device.endpoint == nil {
		return nil
	}

	endpoint := device.endpoint
	device.endpoint = nil
	return endpoint.Close()
}
