package channel

import (
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/period"
)

type SharedMemory struct {
	Macros                  *filter.MacroTable
	ST3                     bool
	SoundBlaster            bool
	DeferOPLPorta           bool
	OPLRealRetrig           bool
	OPLPatchSwap            bool
	IgnoreOffsetRecall      bool
	OffsetWithoutInstrument bool
	VolSlideEveryTick       bool
	ST300Portas             bool
	LowPassFilterEnable     bool
	ST321Effects            bool
	GUSPanning              bool
	// ResetMemoryAtStartOfOrder0 if true will reset the memory registers when the first tick of the first row of the first order pattern plays
	ResetMemoryAtStartOfOrder0 bool
	// ST2/Amiga quirks
	ST2Vibrato          bool
	ST2Tempo            bool
	AmigaSlides         bool
	ZeroVolOptimization bool
	AmigaLimits         bool
	// Mod quirks mode
	ModCompatibility bool
	XMFEffects       bool
	ProTracker       bool
}

func (m *SharedMemory) usesMODEffects() bool {
	return m != nil && (m.ModCompatibility || m.XMFEffects)
}

func (m SharedMemory) portaStep() period.Delta {
	if m.ModCompatibility || m.ST300Portas {
		return 2
	}

	return 4
}
