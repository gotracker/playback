package channel

import "github.com/gotracker/playback/filter"

type SharedMemory struct {
	Macros      *filter.MacroTable
	BeRoTracker bool

	// ModPlugExtensions is true if ModPlug extensions are enabled
	ModPlugExtensions bool
	// RestrictXCommand is true if X commands are restricted
	RestrictXCommand bool
	// ConventionalArpeggio is true if conventional arpeggio behavior is enabled (false = XM-style arpeggio)
	ConventionalArpeggio bool
	// LinearFreqSlides is true if linear frequency slides are enabled (false = amiga-style period-based slides)
	LinearFreqSlides bool
	// ResetMemoryAtStartOfOrder0 if true will reset the memory registers when the first tick of the first row of the first order pattern plays
	ResetMemoryAtStartOfOrder0 bool
}
