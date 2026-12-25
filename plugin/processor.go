package plugin

import (
	"bytes"
	"encoding/binary"
	"math"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/mixing"
)

type Target interface {
	SetParameter(index int, value float32) bool
	SendMIDI(message [3]byte)
}

type Context struct {
	Target      Target
	TickFrames  int
	Rate        int
	BPM         int
	ExternalBPM float64
}

type Processor interface {
	Process(input, output []mixing.StereoFrame, context Context)
	SetParameter(index int, value float32) bool
	PendingFrames() int
}

type SlotHost interface {
	OpenSlot(number uint32, saved *filter.SavedPlugin, mix *filter.SlotMix) (processor Processor, handled bool, err error)
}

type parameters struct {
	values  []float32
	pending int
}

func (params *parameters) PendingFrames() int { return params.pending }

func normalized(value float32) float32 {
	if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
		return 0
	}

	return min(max(value, 0), 1)
}

func (params *parameters) GetParameter(index int) (float32, bool) {
	if index < 0 || index >= len(params.values) {
		return 0, false
	}

	return params.values[index], true
}

func (params *parameters) SetParameter(index int, value float32) bool {
	if index < 0 || index >= len(params.values) {
		return false
	}

	params.values[index] = normalized(value)
	return true
}

func restoreParameters(target interface{ SetParameter(int, float32) bool }, count int, data []byte) bool {
	if len(data) < 4 || count < 0 || count > (len(data)-4)/4 || binary.LittleEndian.Uint32(data) != 0 {
		return false
	}

	for index := range count {
		value := math.Float32frombits(binary.LittleEndian.Uint32(data[4+4*index:]))
		target.SetParameter(index, normalized(value))
	}

	return true
}

func RestoreEcho(data []byte, version uint32) filter.EchoFilterSettings {
	const defaultDelay = 499.0 / 1999
	echo := filter.EchoFilterSettings{WetDryMix: 0.5, Feedback: 0.5, LeftDelay: defaultDelay, RightDelay: defaultDelay}
	if restoreParameters(&echo, 5, data) && version >= 0x01270000 && version < 0x01300600 {
		echo.LeftDelay = max((echo.LeftDelay*2000-1)/1999, 0)
		echo.RightDelay = max((echo.RightDelay*2000-1)/1999, 0)
	}

	return echo
}

func BuiltinName(saved *filter.SavedPlugin) string {
	if saved != nil && string(saved.Type[:]) == "OMPT" && string(saved.Unique[:]) == "LFO " {
		return "LFO"
	}
	if saved != nil && string(saved.Unique[:]) == "Echo" {
		switch string(saved.Type[:]) {
		case "DBM0":
			return "DigiBooster Pro Echo"
		case "SymM":
			return "SymMOD Echo"
		}
	}

	if saved == nil || string(saved.Type[:]) != "OMXD" {
		return ""
	}

	switch binary.LittleEndian.Uint32(saved.Unique[:]) {
	case 0xef985e71:
		return "I3DL2Reverb"
	case 0x87fc0268:
		return "WavesReverb"
	case 0xef011f79:
		return "Compressor"
	case 0xef114c90:
		return "Distortion"
	case 0xdafd8210:
		return "Gargle"
	case 0x120ced89:
		return "ParamEq"
	case 0xefe6629c:
		return "Chorus"
	case 0xefca3d92:
		name, _, _ := bytes.Cut(saved.Library[:], []byte{0})
		if string(name) == "Flanger (Legacy)" || len(saved.Data) == 32 && saved.Version >= 0x01270042 && saved.Version < 0x01300046 {
			return "Flanger (Legacy)"
		}

		return "Flanger"
	}

	return ""
}

func NewBuiltin(saved *filter.SavedPlugin) Processor {
	name := BuiltinName(saved)
	switch name {
	case "LFO":
		return newLFO(saved.Data)
	case "I3DL2Reverb":
		processor := &roomReverb{parameters: parameters{values: []float32{0.9, 0.99, 0, 0.07, 0.3842105, 0.672545433, 0.233333333, 0.85, 0.11, 1, 1, 4980.0 / 19980, 2.0 / 3}}}
		restoreParameters(processor, 13, saved.Data)
		return processor
	case "WavesReverb":
		processor := &wavesReverb{parameters: parameters{values: []float32{1, 1, 1.0 / 3, 0}}}
		restoreParameters(processor, 4, saved.Data)
		return processor
	case "DigiBooster Pro Echo", "SymMOD Echo":
		return newTrackerEcho(name == "SymMOD Echo", saved.Data)
	case "Compressor":
		processor := &compressor{parameters: parameters{values: []float32{0.5, 0.02, 150.0 / 2950, 2.0 / 3, 0.02, 1}}}
		restoreParameters(processor, 6, saved.Data)
		return processor
	case "Distortion":
		processor := &distortion{parameters: parameters{values: []float32{0.7, 0.15, 1, 0.291, 0.291}}}
		restoreParameters(processor, 5, saved.Data)
		return processor
	case "Gargle":
		processor := &gargle{parameters: parameters{values: []float32{0.02, 0}}}
		restoreParameters(processor, 2, saved.Data)
		return processor
	case "ParamEq":
		processor := &paramEQ{parameters: parameters{values: []float32{7920.0 / 15920, 0.314286, 0.5}}}
		restoreParameters(processor, 3, saved.Data)
		return processor
	case "Chorus", "Flanger", "Flanger (Legacy)":
		processor := newModulatedDelay(name)
		restoreParameters(processor, 7, saved.Data)
		return processor
	}

	return nil
}
