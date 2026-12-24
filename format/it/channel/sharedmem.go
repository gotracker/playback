package channel

type SharedMemory struct {
	InstrumentMode  bool
	PitchWheelDepth uint8

	// NoTempoSlides determines whether tempo slides should be ignored.
	NoTempoSlides bool
	// BasicVolumeColumn determines whether the tracker should use the basic volume column for note volume adjustments.
	BasicVolumeColumn bool
	// NoFilterMacros determines whether filter macros should be ignored.
	NoFilterMacros bool
	// Macros holds the macro table used by the tracker.
	Macros *MacroTable
	// ExtendedFilterRange determines whether the tracker should use the extended filter range for IT filters.
	ExtendedFilterRange bool
	// CompatibleGxx determines whether the tracker should use the compatible Gxx effect behavior.
	CompatibleGxx bool
	// RestartPortaSample determines whether the tracker should restart the sample when a portamento effect is applied.
	RestartPortaSample bool
	// LegacyMultiSample determines whether the tracker should use legacy multi-sample behavior.
	LegacyMultiSample bool
	// LegacyCombinedPorta determines whether the tracker should use legacy combined portamento behavior.
	LegacyCombinedPorta bool
	// OldEffectMode performs somewhat different operations for some effects:
	// On:
	//  - Vibrato holds its phase on tick 0, reverses direction and doubles depth
	//  - Sample Offset will ignore the command if it would exceed the length
	// Off:
	//  - Vibrato is updated every frame
	//  - Sample Offset will set the offset to the end of the sample if it would exceed the length
	OldEffectMode bool
	// IgnoreHighOffset determines whether high sample offsets should be ignored when processing the Sample Offset effect (Sxx).
	IgnoreHighOffset bool
	// EFGLinkMode will make effects Exx, Fxx, and Gxx share the same memory
	EFGLinkMode bool
	// ResetMemoryAtStartOfOrder0 if true will reset the memory registers when the first tick of the first row of the first order pattern plays
	ResetMemoryAtStartOfOrder0 bool
}
