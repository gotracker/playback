package filter

import (
	"math"

	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing/volume"
)

type AmigaResponse uint8

const (
	AmigaLEDOnly AmigaResponse = iota
	AmigaA500
	AmigaA1200
	AmigaUnfiltered
)

type amigaLPFChannelData struct {
	fixed  float64
	delay1 float64
	delay2 float64
}

// AmigaLPF is a 12dB/octave 2-pole Butterworth Low-Pass Filter with 3275 Hz cut-off
type AmigaLPF struct {
	channels  [len(volume.StaticMatrix{})]amigaLPFChannelData
	response  AmigaResponse
	fixedGain float64
	gain      float64
	feedback1 float64
	feedback2 float64
	bypass    bool

	playbackRate frequency.Frequency
}

// NewAmigaLPF creates a new AmigaLPF
func NewAmigaLPF(instrument frequency.Frequency) *AmigaLPF {
	return NewAmigaResponse(instrument, AmigaLEDOnly, true)
}

func NewAmigaResponse(rate frequency.Frequency, response AmigaResponse, led bool) *AmigaLPF {
	f := AmigaLPF{response: response, bypass: !led}
	f.SetPlaybackRate(rate)
	return &f
}

func (f *AmigaLPF) ResetHistory() { clear(f.channels[:]) }

func (f *AmigaLPF) SetLED(enabled bool) {
	if f.bypass == !enabled {
		return
	}

	f.bypass = !enabled
	for idx := range f.channels {
		f.channels[idx].delay1, f.channels[idx].delay2 = 0, 0
	}
}

func (f *AmigaLPF) Clone() Filter {
	clone := *f
	return &clone
}

func (f *AmigaLPF) SetPlaybackRate(playback frequency.Frequency) {
	if f.playbackRate == playback {
		return
	}
	f.playbackRate = playback

	f.ResetHistory()
	if playback <= 0 {
		return
	}

	switch f.response {
	case AmigaA500:
		f.fixedGain = 1 / (1 + float64(playback)/(2*math.Pi*4900))
	case AmigaA1200:
		f.fixedGain = 1 / (1 + float64(playback)/(2*math.Pi*32000))
	}

	cutoff := min(3275.0, float64(playback)*0.45)
	warp := 1 / math.Tan(math.Pi*cutoff/float64(playback))
	damping := math.Sqrt2 * math.Pow(10, 0.70/20)
	f.gain = 1 / (1 + damping*warp + warp*warp)
	f.feedback1 = 2 * (warp*warp - 1) * f.gain
	f.feedback2 = (damping*warp - 1 - warp*warp) * f.gain
}

// Filter processes incoming (dry) samples and produces an outgoing filtered (wet) result
func (f *AmigaLPF) Filter(dry volume.Matrix) volume.Matrix {
	if dry.Channels == 0 {
		return volume.Matrix{}
	}
	for idx := range dry.Channels {
		dry.StaticMatrix[idx] = f.process(&f.channels[idx], dry.StaticMatrix[idx])
	}

	return dry
}

func (f *AmigaLPF) ProcessMono(buf []volume.Volume) {
	f.ProcessChannel(0, buf)
}

func (f *AmigaLPF) ProcessChannel(channel int, buf []volume.Volume) {
	state := &f.channels[channel]
	for idx, sample := range buf {
		buf[idx] = f.process(state, sample)
	}
}

func (f *AmigaLPF) process(state *amigaLPFChannelData, sample volume.Volume) volume.Volume {
	if f.response == AmigaUnfiltered || f.playbackRate <= 0 {
		return sample
	}

	input := float64(sample)
	if f.fixedGain > 0 {
		state.fixed += f.fixedGain * (input - state.fixed)
		input = state.fixed
	}

	if f.bypass {
		return volume.Volume(input)
	}

	input *= f.gain
	wet := input + state.delay1
	state.delay1 = 2*input + f.feedback1*wet + state.delay2
	state.delay2 = input + f.feedback2*wet
	return volume.Volume(wet)
}

// UpdateEnv updates the filter with the value from the filter envelope
func (f *AmigaLPF) UpdateEnv(v uint8) {
}
