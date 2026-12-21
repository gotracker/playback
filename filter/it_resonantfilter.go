package filter

import (
	"math"

	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing/volume"

	"github.com/heucuva/optional"
)

type itResonantFilterChannelData struct {
	ynz1 volume.Volume
	ynz2 volume.Volume
}

// ResonantFilter is a modified 2-pole resonant filter
type ResonantFilter struct {
	channels [len(volume.StaticMatrix{})]itResonantFilterChannelData
	a0       volume.Volume
	b0       volume.Volume
	b1       volume.Volume

	enabled             bool
	resonance           optional.Value[uint8]
	cutoff              optional.Value[uint8]
	highpass            bool
	extendedFilterRange bool

	modifier     int
	playbackRate frequency.Frequency
}

type ITResonantFilterParams struct {
	Cutoff              uint8
	Resonance           uint8
	ExtendedFilterRange bool
	Highpass            bool
}

// NewITResonantFilter creates a new resonant filter with the provided cutoff and resonance values
func NewITResonantFilter(cutoff uint8, resonance uint8, extendedFilterRange bool, highpass bool) Filter {
	rf := ResonantFilter{modifier: 256}
	rf.ApplyInstrument(ITResonantFilterParams{Cutoff: cutoff, Resonance: resonance, ExtendedFilterRange: extendedFilterRange, Highpass: highpass})
	return &rf
}

func (f *ResonantFilter) ApplyInstrument(params ITResonantFilterParams) {
	f.highpass = params.Highpass
	f.extendedFilterRange = params.ExtendedFilterRange
	if params.Resonance&0x80 != 0 {
		f.resonance.Set(params.Resonance & 0x7f)
	}

	if params.Cutoff&0x80 != 0 {
		f.cutoff.Set(params.Cutoff & 0x7f)
	}

	f.recalculate(false)
}

func (f *ResonantFilter) SetPlaybackRate(playback frequency.Frequency) {
	if f.playbackRate == playback {
		return
	}

	f.playbackRate = playback
	f.recalculate(false)
}

func (f *ResonantFilter) ResetHistory() { clear(f.channels[:]) }

func (f *ResonantFilter) Clone() Filter {
	clone := *f
	return &clone
}

// Filter processes incoming (dry) samples and produces an outgoing filtered (wet) result
func (f *ResonantFilter) Filter(dry volume.Matrix) volume.Matrix {
	if dry.Channels == 0 {
		return volume.Matrix{}
	}
	for idx := range dry.Channels {
		dry.StaticMatrix[idx] = f.process(&f.channels[idx], dry.StaticMatrix[idx])
	}

	return dry
}

func (f *ResonantFilter) ProcessMono(buf []volume.Volume) {
	f.ProcessChannel(0, buf)
}

func (f *ResonantFilter) ProcessChannel(channel int, buf []volume.Volume) {
	state := &f.channels[channel]
	for idx, sample := range buf {
		buf[idx] = f.process(state, sample)
	}
}

func (f *ResonantFilter) process(state *itResonantFilterChannelData, sample volume.Volume) volume.Volume {
	if !f.enabled {
		return sample
	}

	wet := sample*f.a0 + min(max(state.ynz1, -2), 2)*f.b0 + min(max(state.ynz2, -2), 2)*f.b1
	state.ynz2, state.ynz1 = state.ynz1, wet
	if f.highpass {
		state.ynz1 -= sample
	}

	return wet
}

func (f *ResonantFilter) recalculate(trigger bool) {
	cutoff, set := f.cutoff.Get()
	if !set {
		cutoff = 127
	}

	resonance, _ := f.resonance.Get()
	scaled := int(cutoff) * (f.modifier + 256)
	if scaled == 127*512 && resonance == 0 {
		if trigger {
			f.enabled = false
		}

		return
	}

	if f.playbackRate <= 0 {
		return
	}

	if !f.enabled {
		f.ResetHistory()
		f.enabled = true
	}

	filterRange := 24.0
	if f.extendedFilterRange {
		filterRange = 20
	}

	const dampingFactorDivisor = ((24.0 / 128.0) / 20.0)
	dampingFactor := math.Pow(10.0, -float64(resonance)*dampingFactorDivisor)

	rate := float64(f.playbackRate)
	freq := 110 * math.Exp2(0.25+float64(scaled)/(512*filterRange))
	fc := 2 * math.Pi * min(max(freq, 120), 20000, rate/2)

	var d, e float64
	if f.extendedFilterRange {
		r := fc / rate
		d = (2*dampingFactor - min((1-2*dampingFactor)*r, 2)) / r
		e = 1 / (r * r)
	} else {
		r := rate / fc

		d = dampingFactor*r + dampingFactor - 1.0
		e = r * r
	}

	a := 1.0 / (1.0 + d + e)
	b := (d + e + e) * a
	c := -e * a
	if f.highpass {
		a = 1.0 - a
	}

	f.a0 = volume.Volume(a)
	f.b0 = volume.Volume(b)
	f.b1 = volume.Volume(c)
}

// UpdateEnv updates the filter with the value from the filter envelope
func (f *ResonantFilter) UpdateEnv(value uint8) {
	f.SetEnvelopeModifier(int(value)*8-256, false)
}

func (f *ResonantFilter) SetEnvelopeModifier(modifier int, trigger bool) {
	f.modifier = min(max(modifier, -256), 256)
	f.recalculate(trigger)
}
