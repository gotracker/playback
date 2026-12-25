package settings

import (
	"github.com/heucuva/optional"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/plugin"
	"github.com/gotracker/playback/tracing"
)

type VoiceBudget struct {
	MaxPhysical        int
	ProtectTicks       int
	HoldTicks          int
	Hysteresis         float64
	ResetAndFadeFrames int
	Priority           func(slot int) int
}

const MaxCards = 8

type UserSettings struct {
	Tracer            tracing.TracerWithClose
	SongLoopCount     int
	Platform          Platform
	Cards             []Platform
	CardMap           []int
	ConfigureCard     func(*UserSettings)
	cardVoices        int
	Player            Player
	UseHardwareLimits bool
	Quirks            QuirksUserSettings
	Start             struct {
		Order optional.Value[index.Order] // default: based on song
		Row   optional.Value[index.Row]   // default: 0
		Tempo int                         // 0 = based on song
		BPM   int                         // 0 = based on song
	}
	PlayUntil struct {
		Order optional.Value[index.Order] // default: based on song
		Row   optional.Value[index.Row]   // default: based on song
	}
	LongChannelOutput          bool
	SkipRowText                bool
	IgnoreUnknownEffect        bool
	EnableNewNoteActions       bool
	ITAllSubsongs              bool
	CubicInterpolation         bool
	Resampler                  *sampling.Resampler
	Paula                      sampling.PaulaModel
	MixProfile                 panning.MixProfile
	DisableFT2Ramping          bool
	originalMix                bool
	SoftPanning                bool
	RawMODPeriods              bool
	SoundBlasterFilter         bool
	SoundBlasterFilterOverride optional.Value[bool]
	appliedPlatform            Platform
	appliedPlayer              Player
	beforeGUS                  *sampling.Resampler
	SBProStereo                bool
	SongReverb                 bool
	SongReverbOverride         optional.Value[bool]
	SongReverbDepth            uint8
	OpenMPTOPL3                bool
	DualOPL2                   bool
	OPL2Rhythm                 bool
	VoiceBudget                VoiceBudget
	MissingPlugin              func(filter.PluginID)
	VST2Host                   plugin.VST2Host
	SlotHost                   plugin.SlotHost
	InstrumentRoutes           map[int]uint32
	Transport                  TransportSettings
}

type TransportSettings struct {
	QueuedFrames                func() int64
	RowsPerBeat, RowsPerMeasure int
	LegacyPPQ                   bool
	Observer                    plugin.TransportReceiver
}

type QuirkOverride[T any] = optional.Value[T]

type QuirksUserSettings struct {
	Profile                                    optional.Value[string]
	LinearSlidesOverride                       QuirkOverride[bool]
	PreviousPeriodUsesModifiedPeriodOverride   QuirkOverride[bool]
	PortaToNoteUsesModifiedPeriodOverride      QuirkOverride[bool]
	DoNotProcessEffectsOnMutedChannelsOverride QuirkOverride[bool]
	FT2ExtendedZeroSpeedOverride               QuirkOverride[bool]
}

// Reset applies the defaults
//
//	NOTE: does not reset the Tracer value
func (s *UserSettings) Reset() {
	// don't touch the Tracer here
	s.SongLoopCount = 0
	s.Platform, s.Player, s.UseHardwareLimits = PlatformDefault, PlayerDefault, false
	s.Cards = nil
	s.ConfigureCard = nil
	s.CardMap, s.cardVoices = nil, 0
	s.Quirks = QuirksUserSettings{}
	s.Start.Order.Reset()
	s.Start.Row.Reset()
	s.Start.Tempo = 0
	s.Start.BPM = 0
	s.PlayUntil.Order.Reset()
	s.PlayUntil.Row.Reset()
	s.LongChannelOutput = true
	s.SkipRowText = false
	s.IgnoreUnknownEffect = false
	s.EnableNewNoteActions = true
	s.ITAllSubsongs = false
	s.CubicInterpolation = false
	s.Resampler, s.beforeGUS = nil, nil
	s.Paula = sampling.PaulaOff
	s.MixProfile, s.originalMix, s.SoftPanning = panning.Default, false, false
	s.DisableFT2Ramping = false
	s.RawMODPeriods = false
	s.SoundBlasterFilter = false
	s.SoundBlasterFilterOverride.Reset()
	s.appliedPlatform, s.appliedPlayer = PlatformDefault, PlayerDefault
	s.SBProStereo = false
	s.SongReverb, s.SongReverbDepth = false, 0
	s.SongReverbOverride.Reset()
	s.OpenMPTOPL3 = false
	s.DualOPL2 = false
	s.OPL2Rhythm = false
	s.VoiceBudget = VoiceBudget{}
	s.MissingPlugin = nil
	s.VST2Host = nil
	s.SlotHost, s.InstrumentRoutes = nil, nil
	s.Transport = TransportSettings{}
}

func (s *UserSettings) SetupTracingWithFilename(filename string) error {
	var err error
	s.Tracer, err = tracing.NewFromFilename(filename)
	return err
}

func (s *UserSettings) OutputTraces() {
	if s.Tracer != nil {
		s.Tracer.OutputTraces()
	}
}

func (s *UserSettings) CloseTracing() error {
	if s.Tracer != nil {
		return s.Tracer.Close()
	}
	return nil
}

func (s UserSettings) SetTracingTick(order index.Order, row index.Row, tick int) {
	if s.Tracer == nil {
		return
	}

	s.Tracer.SetTracingTick(order, row, tick)
}

func (s UserSettings) Trace(op string) {
	if s.Tracer == nil {
		return
	}

	s.Tracer.Trace(op)
}

func (s UserSettings) TraceWithComment(op, commentFmt string, commentParams ...any) {
	if s.Tracer == nil {
		return
	}

	s.Tracer.TraceWithComment(op, commentFmt, commentParams...)
}

func (s UserSettings) TraceValueChange(op string, prev, new any) {
	if s.Tracer == nil {
		return
	}

	s.Tracer.TraceValueChange(op, prev, new)
}

func (s UserSettings) TraceValueChangeWithComment(op string, prev, new any, commentFmt string, commentParams ...any) {
	if s.Tracer == nil {
		return
	}

	s.Tracer.TraceValueChangeWithComment(op, prev, new, commentFmt, commentParams...)
}

func (s UserSettings) TraceChannel(ch index.Channel, op string) {
	if s.Tracer == nil {
		return
	}

	s.Tracer.TraceChannel(ch, op)
}

func (s UserSettings) TraceChannelWithComment(ch index.Channel, op, commentFmt string, commentParams ...any) {
	if s.Tracer == nil {
		return
	}

	s.Tracer.TraceChannelWithComment(ch, op, commentFmt, commentParams...)
}

func (s UserSettings) TraceChannelValueChange(ch index.Channel, op string, prev, new any) {
	if s.Tracer == nil {
		return
	}

	s.Tracer.TraceChannelValueChange(ch, op, prev, new)
}

func (s UserSettings) TraceChannelValueChangeWithComment(ch index.Channel, op string, prev, new any, commentFmt string, commentParams ...any) {
	if s.Tracer == nil {
		return
	}

	s.Tracer.TraceChannelValueChangeWithComment(ch, op, prev, new, commentFmt, commentParams...)
}
