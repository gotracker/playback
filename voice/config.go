package voice

import (
	"github.com/gotracker/opl2"
	"github.com/heucuva/optional"

	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/voice/types"
	"github.com/gotracker/playback/voice/vol0optimization"
)

type (
	Period  = types.Period
	Volume  = types.Volume
	Panning = types.Panning
)

type VoiceConfig[TPeriod Period, TGlobalVolume, TMixingVolume, TVolume Volume, TPanning Panning] struct {
	PC                 period.PeriodConverter[TPeriod]
	OPLChip            *opl2.Chip
	OPLChannel         index.OPLChannel
	InitialVolume      TVolume
	InitialMixing      TMixingVolume
	PanEnabled         bool
	InitialPan         TPanning
	FixedPan           optional.Value[panning.Position]
	Vol0Optimization   vol0optimization.Vol0OptimizationSettings
	CubicInterpolation bool
	IntegerMixer       bool
	FT2VolumeRamping   bool
	OriginalMix        bool
	Resampler          *sampling.Resampler
	Paula              *sampling.PaulaSettings
}
