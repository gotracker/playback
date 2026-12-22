package filter

import (
	"math"

	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing/volume"

	"github.com/heucuva/optional"
)

type itResonantFilterChannelData struct {
	ynz1  volume.Volume
	ynz2  volume.Volume
	fixed [2]int32
}

// ResonantFilter is a modified 2-pole resonant filter
type ResonantFilter struct {
	channels      [len(volume.StaticMatrix{})]itResonantFilterChannelData
	a0            volume.Volume
	b0            volume.Volume
	b1            volume.Volume
	subtractInput bool
	integer       bool
	coefficients  [3]int32

	enabled             bool
	suspended           bool
	resonance           optional.Value[uint8]
	cutoff              optional.Value[uint8]
	highpass            bool
	extendedFilterRange bool
	legacyCutoff        bool

	modifier     int
	playbackRate frequency.Frequency
}

type ITResonantFilterParams struct {
	Cutoff              uint8
	Resonance           uint8
	ExtendedFilterRange bool
	Highpass            bool
	BypassOpenCutoff    bool
}

// NewITResonantFilter creates a new resonant filter with the provided cutoff and resonance values
func NewITResonantFilter(cutoff uint8, resonance uint8, extendedFilterRange bool, highpass bool) Filter {
	rf := ResonantFilter{modifier: 256}
	rf.ApplyInstrument(ITResonantFilterParams{Cutoff: cutoff, Resonance: resonance, ExtendedFilterRange: extendedFilterRange, Highpass: highpass})
	return &rf
}

func (f *ResonantFilter) ApplyInstrument(params ITResonantFilterParams) {
	f.highpass = params.Highpass
	f.ApplyControls(params)
}

func (f *ResonantFilter) SetHighpass(highpass bool) {
	f.suspended = false
	f.highpass = highpass
	f.recalculate(false)
}

func (f *ResonantFilter) Suspend() {
	f.enabled = false
	f.suspended = true
}

func (f *ResonantFilter) IsCutoffOpen() bool {
	cutoff, set := f.cutoff.Get()
	return !set || cutoff == 127
}

func (f *ResonantFilter) ApplyControls(params ITResonantFilterParams) {
	f.suspended = false
	f.extendedFilterRange = params.ExtendedFilterRange
	f.legacyCutoff = params.BypassOpenCutoff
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

func (f *ResonantFilter) UseIntegerMixer() {
	if !f.integer {
		f.integer = true
		f.recalculate(false)
	}
}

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

func limitFeedback(value volume.Volume) volume.Volume {
	if value >= -2 && value <= 2 {
		return value
	}

	return min(max(value, -2), 2)
}

func (f *ResonantFilter) ProcessChannel(channel int, buf []volume.Volume) {
	if !f.enabled {
		return
	}

	state := f.channels[channel]
	if f.integer {
		for idx, sample := range buf {
			buf[idx] = f.processInteger(&state.fixed, sample)
		}

		f.channels[channel] = state
		return
	}

	previous := limitFeedback(state.ynz2)
	for idx, sample := range buf {
		current := limitFeedback(state.ynz1)
		wet := sample*f.a0 + current*f.b0 + previous*f.b1
		previous = current
		state.ynz2, state.ynz1 = state.ynz1, wet
		if f.subtractInput {
			state.ynz1 -= sample
		}

		buf[idx] = wet
	}

	f.channels[channel] = state
}

func (f *ResonantFilter) process(state *itResonantFilterChannelData, sample volume.Volume) volume.Volume {
	if !f.enabled {
		return sample
	}

	if f.integer {
		return f.processInteger(&state.fixed, sample)
	}

	wet := sample*f.a0 + min(max(state.ynz1, -2), 2)*f.b0 + min(max(state.ynz2, -2), 2)*f.b1
	state.ynz2, state.ynz1 = state.ynz1, wet
	if f.subtractInput {
		state.ynz1 -= sample
	}

	return wet
}

const filterPrecision = 24

func (f *ResonantFilter) processInteger(state *[2]int32, sample volume.Volume) volume.Volume {
	const sampleUnit, preamp = 1 << 15, 256
	const lower, upper = math.MinInt16 * 2 * preamp, math.MaxInt16 * 2 * preamp
	input := int32(sample*sampleUnit) * preamp
	acc := int64(input)*int64(f.coefficients[0]) +
		int64(min(max(state[0], lower), upper))*int64(f.coefficients[1]) +
		int64(min(max(state[1], lower), upper))*int64(f.coefficients[2])
	wet := int32((acc + 1<<(filterPrecision-1)) >> filterPrecision)
	state[1], state[0] = state[0], wet
	if f.subtractInput {
		state[0] -= input
	}

	return volume.Volume(wet/preamp) / sampleUnit
}

func (f *ResonantFilter) recalculate(trigger bool) {
	if f.suspended {
		return
	}

	cutoff, set := f.cutoff.Get()
	if !set {
		cutoff = 127
	}

	resonance, _ := f.resonance.Get()
	scaled := int(cutoff) * (f.modifier + 256)
	if !f.legacyCutoff && scaled == 127*512 && resonance == 0 {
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

	filterRange := float32(24)
	if f.extendedFilterRange {
		filterRange = 20
	}

	const dampingFactorDivisor float32 = (24.0 / 128.0) / 20.0
	dampingFactor := float32(math.Pow(10, float64(-float32(resonance)*dampingFactorDivisor)))
	rate := float32(f.playbackRate)
	exponent := 0.25 + float32(scaled)/(512*filterRange)
	freq := 110 * float32(math.Exp2(float64(exponent)))
	fc := float32(2*math.Pi) * min(max(freq, 120), 20000, rate/2)

	var loss, energy float32
	if f.extendedFilterRange {
		ratio := fc / rate
		loss = (2*dampingFactor - min((1-2*dampingFactor)*ratio, 2)) / ratio
		energy = 1 / (ratio * ratio)
	} else {
		ratio := rate / fc
		loss = dampingFactor*ratio + dampingFactor - 1
		energy = ratio * ratio
	}

	denominator := 1 + loss + energy
	feed := 1 / denominator
	f.subtractInput = f.highpass
	if f.subtractInput {
		feed = 1 - feed
	}

	f.a0 = volume.Volume(feed)
	f.b0 = volume.Volume((loss + energy + energy) / denominator)
	f.b1 = volume.Volume(-energy / denominator)
	if f.integer {
		for index, value := range [...]volume.Volume{f.a0, f.b0, f.b1} {
			f.coefficients[index] = int32(math.RoundToEven(float64(value) * (1 << filterPrecision)))
		}

		if !f.subtractInput {
			f.coefficients[0] = max(f.coefficients[0], 1)
		}
	}
}

// UpdateEnv updates the filter with the value from the filter envelope
func (f *ResonantFilter) UpdateEnv(value uint8) {
	f.SetEnvelopeModifier(int(value)*8-256, false)
}

func (f *ResonantFilter) SetEnvelopeModifier(modifier int, trigger bool) {
	if trigger {
		f.suspended = false
	}

	f.modifier = min(max(modifier, -256), 256)
	f.recalculate(trigger)
}
