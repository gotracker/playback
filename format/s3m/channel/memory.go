package channel

import (
	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/memory"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/tremor"
)

// Memory is the storage object for custom effect/command values
type Memory struct {
	quarterPeriods bool
	XMFGlide       bool
	STPFraction    byte
	porta          memory.Value[DataEffect]
	vibratoSpeed   memory.Value[DataEffect]
	vibratoDepth   memory.Value[DataEffect]
	vibratoFine    bool
	tremoloSpeed   memory.Value[DataEffect]
	tremoloDepth   memory.Value[DataEffect]
	sampleOffset   memory.Value[uint16]
	noteOffset     int
	offsetNote     bool
	tempo          memory.Value[DataEffect]
	lastNonZero    memory.Value[DataEffect]
	channelSlide   memory.Value[DataEffect]
	panSlide       memory.Value[DataEffect]
	panbrello      memory.Value[DataEffect]
	activeMacro    byte
	globalSlide    memory.Value[DataEffect]
	retrigCount    uint8
	invertSpeed    uint8
	invertDelay    int
	invertOffset   int
	invertStart    bool

	tremorMem tremor.Tremor

	LegacyStereoPan s3mPanning.Panning
	Shared          *SharedMemory
}

// Porta gets or sets the most recent non-zero value (or input) for any Portamento command
func (m *Memory) Porta(input DataEffect) DataEffect {
	return m.porta.Coalesce(input)
}

// Vibrato gets or sets the most recent non-zero value (or input) for Vibrato
func (m *Memory) Vibrato(input DataEffect) (DataEffect, DataEffect) {
	// vibrato is unusual, because each nibble is treated uniquely
	vx := m.vibratoSpeed.Coalesce(input >> 4)
	vy := m.vibratoDepth.Coalesce(input & 0x0f)
	return vx, vy
}

func (m *Memory) vibratoParams(input DataEffect, fine bool) (DataEffect, int) {
	speed, depth := m.Vibrato(input)
	if input&15 != 0 {
		m.vibratoFine = fine
	}

	if m.Shared == nil || !m.Shared.ST3 {
		fine = m.vibratoFine
	}

	scaled := int(depth)
	if !fine {
		scaled *= 4
	}

	if m.Shared != nil && m.Shared.ST2Vibrato {
		scaled *= 2
	}

	return speed, scaled
}

// Tremolo gets or sets the most recent non-zero value (or input) for Vibrato
func (m *Memory) Tremolo(input DataEffect) (DataEffect, DataEffect) {
	// tremolo is unusual, because each nibble is treated uniquely
	vx := m.tremoloSpeed.Coalesce(input >> 4)
	vy := m.tremoloDepth.Coalesce(input & 0x0f)
	return vx, vy
}

func (m *Memory) NoteStartOffset(instrument, note bool) int {
	if instrument {
		m.invertOffset = 0
	}

	m.offsetNote = note
	if m.Shared == nil || !m.Shared.ProTracker && !m.Shared.ST3 && !m.Shared.OffsetWithoutInstrument {
		return 0
	}

	if instrument {
		m.noteOffset = 0
	}

	return m.noteOffset
}

func (m *Memory) applyOffset(offset int) int {
	if m.IsProTracker() {
		m.noteOffset += offset
		start := m.noteOffset
		if m.offsetNote {
			m.noteOffset += offset
		}

		return start
	}

	if m.Shared != nil && (m.Shared.ST3 || m.Shared.OffsetWithoutInstrument) {
		m.noteOffset = offset
	}

	return offset
}

func (m *Memory) SampleOffset(input DataEffect) DataEffect {
	return DataEffect(m.SampleOffsetUnits(uint16(input)))
}

func (m *Memory) SampleOffsetUnits(input uint16) uint16 {
	return m.sampleOffset.Coalesce(input)
}

// TempoDecrease gets or sets the most recent non-zero value (or input) for Tempo Decrease
func (m *Memory) TempoDecrease(input DataEffect) DataEffect {
	return m.tempo.Coalesce(input) & 0xf
}

// TempoIncrease gets or sets the most recent non-zero value (or input) for Tempo Increase
func (m *Memory) TempoIncrease(input DataEffect) DataEffect {
	if input != 0 {
		input |= 0x10
	}

	return m.tempo.Coalesce(input) & 0xf
}

// LastNonZero gets or sets the most recent non-zero value (or input)
func (m *Memory) LastNonZero(input DataEffect) DataEffect {
	return m.lastNonZero.Coalesce(input)
}

// LastNonZero gets or sets the most recent non-zero value (or input)
func (m *Memory) LastNonZeroXY(input DataEffect) (DataEffect, DataEffect) {
	xy := m.LastNonZero(input)
	return xy >> 4, xy & 0x0f
}

// TremorMem returns the Tremor object
func (m *Memory) TremorMem() *tremor.Tremor {
	return &m.tremorMem
}

func (m *Memory) DeferOPLPortamento() bool { return m.Shared != nil && m.Shared.DeferOPLPorta }

func (m *Memory) UseOPL3Portamento() {
	if m.Shared != nil && m.Shared.ST300Portas {
		profile := *m.Shared
		profile.ST300Portas = false
		m.Shared = &profile
	}
}

func (m *Memory) SwapOPLPatch() bool { return m.Shared != nil && m.Shared.OPLPatchSwap }

func (m *Memory) SuppressEndedRetrigger() bool {
	return m.Shared != nil && m.Shared.SoundBlaster
}

func (m *Memory) UseQuarterPeriods() { m.quarterPeriods = true }

func (m *Memory) FT2Waveforms() bool { return m.Shared != nil && m.Shared.ModCompatibility }

func (m *Memory) IsProTracker() bool {
	return m.Shared != nil && m.Shared.ProTracker
}

func (m *Memory) PatternLoopPolicy() machine.PatternLoopMode {
	if m.Shared != nil && m.Shared.ModCompatibility {
		return machine.LoopMOD
	}

	return machine.LoopST3
}

// Retrigger is called when a voice is triggered
func (m *Memory) Retrigger() {
	m.retrigCount = 0
}

// StartOrder is called when the first order's row at tick 0 is started
func (m *Memory) StartOrder0() {
	if m.Shared.ResetMemoryAtStartOfOrder0 {
		m.XMFGlide = false
		m.porta.Reset()
		m.vibratoSpeed.Reset()
		m.vibratoDepth.Reset()
		m.vibratoFine = false
		m.tremoloSpeed.Reset()
		m.tremoloDepth.Reset()
		m.sampleOffset.Reset()
		m.tempo.Reset()
		m.lastNonZero.Reset()
		m.channelSlide.Reset()
		m.panSlide.Reset()
		m.panbrello.Reset()
		m.activeMacro = 0
		m.globalSlide.Reset()
		m.retrigCount = 0
	}
}
