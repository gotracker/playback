package channel

import (
	"github.com/gotracker/playback/memory"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/tremor"
)

// Memory is the storage object for custom effect/effect values
type Memory struct {
	portaToNote         memory.Value[uint16]
	vibrato             memory.Value[DataEffect]
	sampleOffset        memory.Value[DataEffect]
	highOffset          int
	retrigLevel         memory.Value[DataEffect]
	retrigSpeed         memory.Value[DataEffect]
	retrigCount         uint8
	retrigNote          bool
	retrigInst          bool
	retrigVolume        bool
	retrigNonzeroVolume bool
	tempoDecrease       memory.Value[DataEffect]
	tempoIncrease       memory.Value[DataEffect]
	portaDown           memory.Value[DataEffect]
	portaUp             memory.Value[DataEffect]
	tremolo             memory.Value[DataEffect]
	tremor              memory.Value[DataEffect]
	volumeSlide         memory.Value[DataEffect]
	panSlide            memory.Value[DataEffect]
	panbrello           memory.Value[DataEffect]
	activeMacro         byte
	lastMacroValue      byte
	globalVolumeSlide   memory.Value[DataEffect]
	finePortaUp         memory.Value[DataEffect]
	finePortaDown       memory.Value[DataEffect]
	fineVolumeSlideUp   memory.Value[DataEffect]
	fineVolumeSlideDown memory.Value[DataEffect]
	extraFinePortaUp    memory.Value[DataEffect]
	extraFinePortaDown  memory.Value[DataEffect]

	tremorMem tremor.Tremor

	Shared *SharedMemory
}

// PortaToNote gets or sets the most recent non-zero value (or input) for Portamento-to-note
func (m *Memory) PortaToNote(input DataEffect) DataEffect {
	return DataEffect(m.portaToNote.Coalesce(uint16(input)))
}

func (m *Memory) FT2Arpeggio() bool {
	return m.Shared == nil || !m.Shared.ConventionalArpeggio
}

func (*Memory) FT2Waveforms() bool { return true }

// Vibrato gets or sets the most recent non-zero value (or input) for Vibrato
func (m *Memory) Vibrato(input DataEffect) (DataEffect, DataEffect) {
	return m.vibrato.CoalesceNibbles(input)
}

// VibratoSpeed gets or sets the most recent non-zero value (or input) for Vibrato Speed
func (m *Memory) VibratoSpeed(input DataEffect) DataEffect {
	speed, _ := m.Vibrato(input << 4)
	return speed
}

// SampleOffset gets or sets the most recent non-zero value (or input) for Sample Offset
func (m *Memory) SampleOffset(input DataEffect) DataEffect {
	return m.sampleOffset.Coalesce(input)
}

// TempoDecrease gets or sets the most recent non-zero value (or input) for Tempo Decrease
func (m *Memory) TempoDecrease(input DataEffect) DataEffect {
	return m.tempoDecrease.Coalesce(input)
}

// TempoIncrease gets or sets the most recent non-zero value (or input) for Tempo Increase
func (m *Memory) TempoIncrease(input DataEffect) DataEffect {
	return m.tempoIncrease.Coalesce(input)
}

// PortaDown gets or sets the most recent non-zero value (or input) for Portamento Down
func (m *Memory) PortaDown(input DataEffect) DataEffect {
	return m.portaDown.Coalesce(input)
}

// PortaUp gets or sets the most recent non-zero value (or input) for Portamento Up
func (m *Memory) PortaUp(input DataEffect) DataEffect {
	return m.portaUp.Coalesce(input)
}

// Tremolo gets or sets the most recent non-zero value (or input) for Tremolo
func (m *Memory) Tremolo(input DataEffect) (DataEffect, DataEffect) {
	return m.tremolo.CoalesceNibbles(input)
}

// Tremor gets or sets the most recent non-zero value (or input) for Tremor
func (m *Memory) Tremor(input DataEffect) (DataEffect, DataEffect) {
	return m.tremor.CoalesceXY(input)
}

// VolumeSlide gets or sets the most recent non-zero value (or input) for Volume Slide
func (m *Memory) VolumeSlide(input DataEffect) (DataEffect, DataEffect) {
	return m.volumeSlide.CoalesceXY(input)
}

// GlobalVolumeSlide gets or sets the most recent non-zero value (or input) for Global Volume Slide
func (m *Memory) GlobalVolumeSlide(input DataEffect) (DataEffect, DataEffect) {
	return m.globalVolumeSlide.CoalesceXY(input)
}

// FinePortaUp gets or sets the most recent non-zero value (or input) for Fine Portamento Up
func (m *Memory) FinePortaUp(input DataEffect) DataEffect {
	return m.finePortaUp.Coalesce(input & 0x0F)
}

// FinePortaDown gets or sets the most recent non-zero value (or input) for Fine Portamento Down
func (m *Memory) FinePortaDown(input DataEffect) DataEffect {
	return m.finePortaDown.Coalesce(input & 0x0F)
}

// FineVolumeSlideUp gets or sets the most recent non-zero value (or input) for Fine Volume Slide Up
func (m *Memory) FineVolumeSlideUp(input DataEffect) DataEffect {
	return m.fineVolumeSlideUp.Coalesce(input & 0x0F)
}

// FineVolumeSlideDown gets or sets the most recent non-zero value (or input) for Fine Volume Slide Down
func (m *Memory) FineVolumeSlideDown(input DataEffect) DataEffect {
	return m.fineVolumeSlideDown.Coalesce(input & 0x0F)
}

// ExtraFinePortaUp gets or sets the most recent non-zero value (or input) for Extra Fine Portamento Up
func (m *Memory) ExtraFinePortaUp(input DataEffect) DataEffect {
	return m.extraFinePortaUp.Coalesce(input & 0x0F)
}

// ExtraFinePortaDown gets or sets the most recent non-zero value (or input) for Extra Fine Portamento Down
func (m *Memory) ExtraFinePortaDown(input DataEffect) DataEffect {
	return m.extraFinePortaDown.Coalesce(input & 0x0F)
}

func (m *Memory) ResetInstrumentTremor() {
	m.tremorMem.FT2Instrument()
}

// TremorMem returns the Tremor object
func (m *Memory) TremorMem() *tremor.Tremor {
	return &m.tremorMem
}

func (*Memory) PatternLoopPolicy() machine.PatternLoopMode {
	return machine.LoopFT2
}

func (m *Memory) Retrigger() {
}

// StartOrder is called when the first order's row at tick 0 is started
func (m *Memory) StartOrder0() {
	if m.Shared.ResetMemoryAtStartOfOrder0 {
		m.portaToNote.Reset()
		m.vibrato.Reset()
		m.sampleOffset.Reset()
		m.highOffset = 0
		m.retrigLevel.Reset()
		m.retrigSpeed.Reset()
		m.retrigCount = 0
		m.tempoDecrease.Reset()
		m.tempoIncrease.Reset()
		m.portaDown.Reset()
		m.portaUp.Reset()
		m.tremolo.Reset()
		m.tremor.Reset()
		m.tremorMem.Reset()
		m.volumeSlide.Reset()
		m.panSlide.Reset()
		m.panbrello.Reset()
		m.activeMacro, m.lastMacroValue = 0, 0
		m.globalVolumeSlide.Reset()
		m.finePortaUp.Reset()
		m.finePortaDown.Reset()
		m.fineVolumeSlideUp.Reset()
		m.fineVolumeSlideDown.Reset()
		m.extraFinePortaUp.Reset()
		m.extraFinePortaDown.Reset()
	}
}
