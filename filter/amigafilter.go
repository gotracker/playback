package filter

import (
	"math"

	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing/volume"
)

type amigaLPFChannelData struct {
	ynz1 volume.Volume
	ynz2 volume.Volume
}

// AmigaLPF is a 12dB/octave 2-pole Butterworth Low-Pass Filter with 3275 Hz cut-off
type AmigaLPF struct {
	channels [len(volume.StaticMatrix{})]amigaLPFChannelData
	a0       volume.Volume
	b0       volume.Volume
	b1       volume.Volume

	playbackRate frequency.Frequency
}

// NewAmigaLPF creates a new AmigaLPF
func NewAmigaLPF(instrument frequency.Frequency) *AmigaLPF {
	var f AmigaLPF
	f.SetPlaybackRate(instrument)
	return &f
}

func (f *AmigaLPF) ResetHistory() { clear(f.channels[:]) }

func (f *AmigaLPF) Clone() Filter {
	clone := *f
	return &clone
}

func (f *AmigaLPF) SetPlaybackRate(playback frequency.Frequency) {
	if f.playbackRate == playback {
		return
	}
	f.playbackRate = playback

	freq := 3275.0

	f2 := float64(playback) / 2.0
	if freq > f2 {
		freq = f2
	}

	fc := freq * 2.0 * math.Pi

	r := float64(playback) / fc

	d := r
	e := r * r

	a := 1.0 / (1.0 + d + e)
	b := (d + e + e) * a
	c := -e * a

	f.a0 = volume.Volume(a)
	f.b0 = volume.Volume(b)
	f.b1 = volume.Volume(c)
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
	wet := min(max(sample*f.a0+state.ynz1*f.b0+state.ynz2*f.b1, -1), 1)
	state.ynz2, state.ynz1 = state.ynz1, wet
	return wet
}

// UpdateEnv updates the filter with the value from the filter envelope
func (f *AmigaLPF) UpdateEnv(v uint8) {
}
