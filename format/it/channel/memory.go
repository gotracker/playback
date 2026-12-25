package channel

import (
	"github.com/gotracker/playback/memory"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/tremor"
)

// Memory is the storage object for custom effect/effect values
type Memory struct {
	volumeSlide        memory.Value[DataEffect] `usage:"Dxy"`
	porta              memory.Value[DataEffect] `usage:"Exx/Fxx"`
	portaToNote        memory.Value[DataEffect] `usage:"Gxx"`
	vibrato            memory.Value[DataEffect] `usage:"Hxy"`
	vibratoDepth       DataEffect
	tremor             memory.Value[DataEffect] `usage:"Ixy"`
	arpeggio           memory.Value[DataEffect] `usage:"Jxy"`
	channelVolumeSlide memory.Value[DataEffect] `usage:"Nxy"`
	sampleOffset       memory.Value[uint16]     `usage:"Oxx"`
	panningSlide       memory.Value[DataEffect] `usage:"Pxy"`
	retrigVolumeSlide  memory.Value[DataEffect] `usage:"Qxy"`
	tremolo            memory.Value[DataEffect] `usage:"Rxy"`
	special            memory.Value[DataEffect] `usage:"Sxx"`
	tempo              memory.Value[int]        `usage:"Txx"`
	globalVolumeSlide  memory.Value[DataEffect] `usage:"Wxy"`
	panbrello          memory.Value[DataEffect] `usage:"Yxy"`
	volChanVolumeSlide memory.Value[DataEffect] `usage:"vDxy"`

	retrigCount     DataEffect
	activeMacro     DataEffect
	lastMacroValue  byte
	retrigNote      bool
	tremorMem       tremor.Tremor
	tremorRemaining int
	HighOffset      int
	noteOffset      int

	OffsetWithoutInstrument bool
	Shared                  *SharedMemory
}

func (m *Memory) NoteStartOffset(instrument, normal bool) int {
	if instrument {
		m.noteOffset = 0
	}

	if !normal || !m.OffsetWithoutInstrument {
		return 0
	}

	return m.noteOffset
}

func (m *Memory) RememberNoteOffset(position int) {
	if m.OffsetWithoutInstrument {
		m.noteOffset = position
	}
}

func (m *Memory) ITPortaSettings() (compatible, restart, legacyDefaults bool) {
	if m.Shared == nil {
		return false, false, false
	}

	return m.Shared.CompatibleGxx, m.Shared.RestartPortaSample, m.Shared.LegacyMultiSample
}

// VolumeSlide gets or sets the most recent non-zero value (or input) for Volume Slide
func (m *Memory) VolumeSlide(input DataEffect) (DataEffect, DataEffect) {
	return m.volumeSlide.CoalesceXY(input)
}

// VolChanVolumeSlide gets or sets the most recent non-zero value (or input) for Volume Slide (from the volume channel)
func (m *Memory) VolChanVolumeSlide(input DataEffect) DataEffect {
	return m.volChanVolumeSlide.Coalesce(input)
}

// PortaDown gets or sets the most recent non-zero value (or input) for Portamento Down
func (m *Memory) PortaDown(input DataEffect) DataEffect {
	return m.porta.Coalesce(input)
}

// PortaUp gets or sets the most recent non-zero value (or input) for Portamento Up
func (m *Memory) PortaUp(input DataEffect) DataEffect {
	return m.porta.Coalesce(input)
}

// PortaToNote gets or sets the most recent non-zero value (or input) for Portamento-to-note
func (m *Memory) PortaToNote(input DataEffect) DataEffect {
	if m.Shared.EFGLinkMode {
		return m.porta.Coalesce(input)
	}

	return m.portaToNote.Coalesce(input)
}

// Vibrato gets or sets the most recent non-zero value (or input) for Vibrato
func (m *Memory) Vibrato(input DataEffect) (DataEffect, DataEffect) {
	speed, raw := m.vibrato.CoalesceNibbles(input)
	if input&15 != 0 {
		m.vibratoDepth = raw * 4
	}

	return speed, raw
}

func (m *Memory) vibratoParams(input DataEffect, fine bool) (DataEffect, DataEffect) {
	speed, raw := m.Vibrato(input)
	if fine && input&15 != 0 {
		m.vibratoDepth = raw
	}

	return speed, m.vibratoDepth
}

// Tremor gets or sets the most recent non-zero value (or input) for Tremor
func (m *Memory) Tremor(input DataEffect) (DataEffect, DataEffect) {
	return m.tremor.CoalesceXY(input)
}

// Arpeggio gets or sets the most recent non-zero value (or input) for Arpeggio
func (m *Memory) Arpeggio(input DataEffect) (DataEffect, DataEffect) {
	return m.arpeggio.CoalesceXY(input)
}

// ChannelVolumeSlide gets or sets the most recent non-zero value (or input) for Channel Volume Slide
func (m *Memory) ChannelVolumeSlide(input DataEffect) (DataEffect, DataEffect) {
	return m.channelVolumeSlide.CoalesceXY(input)
}

// SampleOffset gets or sets the most recent non-zero value (or input) for Sample Offset
func (m *Memory) SampleOffset(input DataEffect) DataEffect {
	return DataEffect(m.SampleOffsetUnits(uint16(input)))
}

func (m *Memory) SampleOffsetUnits(input uint16) uint16 {
	return m.sampleOffset.Coalesce(input)
}

func (m *Memory) MIDIOffset() byte { return byte(m.SampleOffset(0)) }

// PanningSlide gets or sets the most recent non-zero value (or input) for Panning Slide
func (m *Memory) PanningSlide(input DataEffect) DataEffect {
	return m.panningSlide.Coalesce(input)
}

// RetrigVolumeSlide gets or sets the most recent non-zero value (or input) for Retrigger+VolumeSlide
func (m *Memory) RetrigVolumeSlide(input DataEffect) (DataEffect, DataEffect) {
	return m.retrigVolumeSlide.CoalesceXY(input)
}

// Tremolo gets or sets the most recent non-zero value (or input) for Tremolo
func (m *Memory) Tremolo(input DataEffect) (DataEffect, DataEffect) {
	return m.tremolo.CoalesceNibbles(input)
}

func (m *Memory) TempoDecrease(input DataEffect) DataEffect {
	return DataEffect(m.tempo.Coalesce(int(input)) & 0xf)
}

func (m *Memory) TempoIncrease(input DataEffect) DataEffect {
	if input != 0 {
		input |= 0x10
	}

	return DataEffect(m.tempo.Coalesce(int(input)) & 0xf)
}

// GlobalVolumeSlide gets or sets the most recent non-zero value (or input) for Global Volume Slide
func (m *Memory) GlobalVolumeSlide(input DataEffect) (DataEffect, DataEffect) {
	return m.globalVolumeSlide.CoalesceXY(input)
}

// Panbrello gets or sets the most recent non-zero value (or input) for Panbrello
func (m *Memory) Panbrello(input DataEffect) (DataEffect, DataEffect) {
	return m.panbrello.CoalesceNibbles(input)
}

// TremorMem returns the Tremor object
func (m *Memory) TremorMem() *tremor.Tremor {
	return &m.tremorMem
}

func (*Memory) PatternLoopPolicy() machine.PatternLoopMode {
	return machine.LoopIT
}

// Retrigger runs certain operations when a note is retriggered
func (m *Memory) Retrigger() {
}

// StartOrder is called when the first order's row at tick 0 is started
func (m *Memory) StartOrder0() {
	if m.Shared.ResetMemoryAtStartOfOrder0 {
		m.volumeSlide.Reset()
		m.porta.Reset()
		m.portaToNote.Reset()
		m.vibrato.Reset()
		m.vibratoDepth = 0
		m.tremor.Reset()
		m.tremorMem.Reset()
		m.tremorRemaining = 0
		m.arpeggio.Reset()
		m.channelVolumeSlide.Reset()
		m.sampleOffset.Reset()
		m.panningSlide.Reset()
		m.retrigVolumeSlide.Reset()
		m.retrigCount = 0
		m.tremolo.Reset()
		m.special.Reset()
		m.activeMacro = 0
		m.lastMacroValue = 0
		m.tempo.Reset()
		m.HighOffset = 0
		m.noteOffset = 0
		m.globalVolumeSlide.Reset()
		m.panbrello.Reset()
		m.volChanVolumeSlide.Reset()
	}
}
