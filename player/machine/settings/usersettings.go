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

type UserSettings struct {
	Tracer        tracing.TracerWithClose
	SongLoopCount int
	Quirks        QuirksUserSettings
	Start         struct {
		Order optional.Value[index.Order] // default: based on song
		Row   optional.Value[index.Row]   // default: 0
		Tempo int                         // 0 = based on song
		BPM   int                         // 0 = based on song
	}
	PlayUntil struct {
		Order optional.Value[index.Order] // default: based on song
		Row   optional.Value[index.Row]   // default: based on song
	}
	LongChannelOutput    bool
	SkipRowText          bool
	IgnoreUnknownEffect  bool
	EnableNewNoteActions bool
	ITAllSubsongs        bool
	CubicInterpolation   bool
	Resampler            *sampling.Resampler
	Paula                sampling.PaulaModel
	MixProfile           panning.MixProfile
	SoftPanning          bool
	RawMODPeriods        bool
	SoundBlasterFilter   bool
	SongReverb           bool
	SongReverbDepth      uint8
	OpenMPTOPL3          bool
	OPL2Rhythm           bool
	VoiceBudget          VoiceBudget
	MissingPlugin        func(filter.PluginID)
	VST2Host             plugin.VST2Host
	SlotHost             plugin.SlotHost
	InstrumentRoutes     map[int]uint32
	Transport            TransportSettings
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
}

// Reset applies the defaults
//
//	NOTE: does not reset the Tracer value
func (s *UserSettings) Reset() {
	// don't touch the Tracer here
	s.SongLoopCount = 0
	s.Quirks.Profile.Reset()
	s.Quirks.LinearSlidesOverride = QuirkOverride[bool]{}
	s.Quirks.PreviousPeriodUsesModifiedPeriodOverride = QuirkOverride[bool]{}
	s.Quirks.PortaToNoteUsesModifiedPeriodOverride = QuirkOverride[bool]{}
	s.Quirks.DoNotProcessEffectsOnMutedChannelsOverride = QuirkOverride[bool]{}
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
	s.Resampler = nil
	s.Paula = sampling.PaulaOff
	s.MixProfile, s.SoftPanning = panning.Default, false
	s.RawMODPeriods = false
	s.SoundBlasterFilter = false
	s.SongReverb, s.SongReverbDepth = false, 0
	s.OpenMPTOPL3 = false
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
