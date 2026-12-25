package plugin

import (
	"bytes"
	"math"
	"strings"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
)

type VST2Identity struct {
	filter.PluginID
	Shell   uint32
	Library string
}

type VST2Host interface {
	ResolveVST2(VST2Identity) (factory func() (VST2Instance, error), approved bool)
}

type VST2Info struct {
	Inputs, Outputs, Parameters, Programs int
	Instrument                            bool
}

type VST2Instance interface {
	Info() VST2Info
	SetChunk(data []byte, bank bool) error
	SetProgram(index int) error
	SetParameter(index int, value float32) error
	Events(messages [][3]byte) error
	Process(inputs, outputs [][]float32, frames, rate int, send func([3]byte)) error
	Close() error
}

type MIDIEvent struct {
	Short  [3]byte
	SysEx  []byte
	Offset int
}

type SysExTarget interface {
	SendSysEx(message []byte)
}

func (event MIDIEvent) forward(target Target) {
	if target == nil || event.Offset < 0 || (event.SysEx != nil && !validSysEx(event.SysEx)) || (event.SysEx == nil && event.Short[0] == 0xf0) {
		return
	}

	if receiver, ok := target.(EventTarget); ok {
		receiver.SendEvent(event)
	} else if event.SysEx == nil {
		target.SendMIDI(event.Short)
	} else if receiver, ok := target.(SysExTarget); ok {
		receiver.SendSysEx(event.SysEx)
	}
}

type VST2MIDI interface {
	MIDIEvents(events []MIDIEvent) error
	ProcessMIDI(inputs, outputs [][]float32, frames, rate int, send func(MIDIEvent)) error
}

type VST2 struct {
	instance      VST2Instance
	info          VST2Info
	input, output [][]float32
	messages      [][3]byte
	midi          VST2MIDI
	events        []MIDIEvent
	parameters    map[int]float32
	failed        bool
}

func libraryName(saved *filter.SavedPlugin) string {
	raw, _, _ := bytes.Cut(saved.Library[:], []byte{0})
	if saved.Version >= 0x01220701 {
		return strings.ToValidUTF8(string(raw), "\ufffd")
	}

	const extended = "\u20ac\u0081\u201a\u0192\u201e\u2026\u2020\u2021\u02c6\u2030\u0160\u2039\u0152\u008d\u017d\u008f\u0090\u2018\u2019\u201c\u201d\u2022\u2013\u2014\u02dc\u2122\u0161\u203a\u0153\u009d\u017e\u0178"
	var name strings.Builder
	for _, value := range raw {
		char := rune(value)
		if value >= 128 && value < 160 {
			char = []rune(extended)[value-128]
		}

		name.WriteRune(char)
	}

	return name.String()
}

func OpenVST2(host VST2Host, saved *filter.SavedPlugin, mix *filter.SlotMix) *VST2 {
	if host == nil || saved == nil || string(saved.Type[:]) != "PtsV" {
		return nil
	}

	factory, approved := host.ResolveVST2(VST2Identity{
		PluginID: saved.PluginID,
		Shell:    saved.Shell,
		Library:  libraryName(saved),
	})
	if !approved || factory == nil {
		return nil
	}

	instance, err := factory()
	if err != nil || instance == nil {
		if instance != nil {
			instance.Close()
		}

		return nil
	}

	info := instance.Info()
	if min(info.Inputs, info.Outputs, info.Parameters, info.Programs) < 0 || max(info.Inputs, info.Outputs) > 256 {
		instance.Close()
		return nil
	}

	adapter := &VST2{instance: instance, info: info, input: make([][]float32, info.Inputs), output: make([][]float32, info.Outputs)}
	adapter.midi, _ = instance.(VST2MIDI)
	if bytes.HasPrefix(saved.Data, []byte("fEvN")) {
		bank := saved.Program >= 0 && int(saved.Program) < info.Programs
		err = instance.SetChunk(bytes.Clone(saved.Data[4:]), bank)
		if err == nil && bank {
			err = instance.SetProgram(int(saved.Program))
		}
	} else if info.Parameters <= len(saved.Data)/4 {
		restoreParameters(adapter, info.Parameters, saved.Data)
	}

	if err != nil || adapter.failed {
		adapter.Close()
		return nil
	}

	if saved.Version < 0x01320011 {
		if info.Instrument {
			mix.Mode = 6
		}

		if info.Inputs == 0 {
			mix.Flags &^= 8
		}
	}

	return adapter
}

func (adapter *VST2) Close() error {
	if adapter.instance == nil {
		return nil
	}

	instance := adapter.instance
	adapter.instance, adapter.failed, adapter.messages = nil, true, nil
	adapter.midi, adapter.events, adapter.parameters = nil, nil, nil
	return instance.Close()
}

func (adapter *VST2) SetEditor(open bool) bool {
	editor, ok := adapter.instance.(interface{ SetEditor(bool) error })
	return ok && !adapter.failed && editor.SetEditor(open) == nil
}

func (adapter *VST2) PendingFrames() int {
	if source, ok := adapter.instance.(interface{ PendingFrames() int }); ok && !adapter.failed {
		return source.PendingFrames()
	}

	return 0
}

func (adapter *VST2) LatencyFrames() int {
	if source, ok := adapter.instance.(interface{ LatencyFrames() int }); ok && !adapter.failed {
		return source.LatencyFrames()
	}

	return 0
}

func (adapter *VST2) Bypassed() bool  { return adapter.failed }
func (adapter *VST2) HasOutput() bool { return adapter.info.Outputs > 0 }

func (adapter *VST2) GetParameter(index int) (float32, bool) {
	if adapter.failed || index < 0 || index >= adapter.info.Parameters {
		return 0, false
	}

	if source, ok := adapter.instance.(interface{ GetParameter(int) (float32, bool) }); ok {
		if value, available := source.GetParameter(index); available {
			return normalized(value), true
		}
	}

	value, ok := adapter.parameters[index]
	return value, ok
}

func (adapter *VST2) SetParameter(index int, value float32) bool {
	if adapter.failed || index < 0 || index >= adapter.info.Parameters {
		return false
	}

	value = normalized(value)
	if err := adapter.instance.SetParameter(index, value); err != nil {
		adapter.failed = true
		return false
	}

	if adapter.parameters == nil {
		adapter.parameters = make(map[int]float32)
	}

	adapter.parameters[index] = value
	return true
}

func (adapter *VST2) SendMIDI(message [3]byte) {
	adapter.SendEvent(MIDIEvent{Short: message})
}

func (adapter *VST2) SendEvent(event MIDIEvent) {
	message := event.Short
	if adapter.failed || event.Offset < 0 || (event.SysEx == nil && message[0] == 0xf0) {
		return
	}

	if event.SysEx != nil {
		if adapter.midi == nil || !validSysEx(event.SysEx) {
			return
		}

		event.SysEx = bytes.Clone(event.SysEx)
	}

	if adapter.midi != nil {
		index := len(adapter.events)
		noteOff := event.SysEx == nil && message[0]&0xf0 == 0x80
		for index > 0 && (adapter.events[index-1].Offset > event.Offset || noteOff && adapter.events[index-1].Offset == event.Offset) {
			index--
		}

		adapter.events = append(adapter.events, event)
		copy(adapter.events[index+1:], adapter.events[index:])
		adapter.events[index] = event
		return
	}

	adapter.messages = append(adapter.messages, message)
	if message[0]&0xf0 == 0x80 {
		copy(adapter.messages[1:], adapter.messages)
		adapter.messages[0] = message
	}
}

func validSysEx(message []byte) bool {
	if len(message) < 2 || message[0] != 0xf0 || message[len(message)-1] != 0xf7 {
		return false
	}

	for _, value := range message[1 : len(message)-1] {
		if value >= 0x80 {
			return false
		}
	}

	return true
}

func (adapter *VST2) SendSysEx(message []byte) {
	if message != nil {
		adapter.SendEvent(MIDIEvent{SysEx: message})
	}
}

func prepareChannels(channels [][]float32, frames int) {
	for index, channel := range channels {
		if cap(channel) < frames {
			channel = make([]float32, frames)
		} else {
			channel = channel[:frames]
			clear(channel)
		}

		channels[index] = channel
	}
}

func (adapter *VST2) Process(input, output []mixing.StereoFrame, context Context) {
	if !adapter.failed && len(adapter.events) > 0 {
		adapter.failed = adapter.midi.MIDIEvents(adapter.events) != nil
		clear(adapter.events)
		adapter.events = adapter.events[:0]
	} else if !adapter.failed && len(adapter.messages) > 0 {
		adapter.failed = adapter.instance.Events(adapter.messages) != nil
		adapter.messages = adapter.messages[:0]
	}

	if adapter.failed {
		copy(output, input)
		return
	}

	prepareChannels(adapter.input, len(input))
	prepareChannels(adapter.output, len(input))
	for frame, pair := range input {
		switch len(adapter.input) {
		case 0:
		case 1:
			adapter.input[0][frame] = float32(pair[0]+pair[1]) * 0.5
		default:
			adapter.input[0][frame], adapter.input[1][frame] = float32(pair[0]), float32(pair[1])
		}
	}

	var err error
	if adapter.midi != nil {
		err = adapter.midi.ProcessMIDI(adapter.input, adapter.output, len(input), context.Rate, func(event MIDIEvent) {
			event.forward(context.Target)
		})
	} else {
		err = adapter.instance.Process(adapter.input, adapter.output, len(input), context.Rate, func(message [3]byte) {
			MIDIEvent{Short: message}.forward(context.Target)
		})
	}

	if err != nil {
		adapter.failed = true
		copy(output, input)
		return
	}

	clear(output)
	for index, channel := range adapter.output {
		lastOdd := index == len(adapter.output)-1 && index%2 == 0
		for frame, value := range channel {
			if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
				continue
			}

			if lastOdd {
				if index > 0 {
					value *= 0.5
				}

				output[frame][0] += volume.Volume(value)
				output[frame][1] += volume.Volume(value)
			} else {
				output[frame][index%2] += volume.Volume(value)
			}
		}
	}
}
