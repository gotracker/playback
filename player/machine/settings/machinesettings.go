package settings

import (
	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/oscillator"
)

type (
	Period  = voice.Period
	Volume  = voice.Volume
	Panning = voice.Panning
)

type FilterFactoryFunc func(instrument frequency.Frequency) (filter.Filter, error)

type MachineSettings[TPeriod Period, TGlobalVolume, TMixingVolume, TVolume Volume, TPanning Panning] struct {
	PeriodConverter      song.PeriodCalculator[TPeriod]
	GetFilterFactory     func(name string, instrumentRate frequency.Frequency, params any) (filter.Filter, error)
	GetVibratoFactory    func() (oscillator.Oscillator, error)
	GetTremoloFactory    func() (oscillator.Oscillator, error)
	GetPanbrelloFactory  func() (oscillator.Oscillator, error)
	VoiceFactory         voice.VoiceFactory[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]
	OPL2Enabled          bool
	ModLimits            bool
	ContinuousDelayTicks bool
	MaxMixChannels       int
	Quirks               MachineQuirks
}

func (ms *MachineSettings[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SampleMix(data song.Data, user *UserSettings) *song.SampleMix {
	provider, ok := data.(interface{ GetSampleMix() *song.SampleMix })
	if !ok {
		return nil
	}

	mix := provider.GetSampleMix()
	if source, ok := data.(interface {
		MODPeriodConverter() period.PeriodConverter[TPeriod]
	}); ok {
		if converter := source.MODPeriodConverter(); converter != nil {
			if !user.EnableNewNoteActions || user.RawMODPeriods {
				return nil
			}

			ms.PeriodConverter = converter
		}
	}

	return mix
}

func (ms *MachineSettings[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) NewVoice(playback *Playback, config voice.VoiceConfig[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) voice.RenderVoice[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning] {
	config.PC = ms.PeriodConverter
	config.OriginalMix = playback.OriginalMix
	config.Resampler = playback.Resampler
	config.Paula = playback.VoiceDAC
	return ms.VoiceFactory.NewVoice(config)
}

type MachineQuirks struct {
	Profile                            string
	PreviousPeriodUsesModifiedPeriod   bool
	PortaToNoteUsesModifiedPeriod      bool
	DoNotProcessEffectsOnMutedChannels bool
	FT2ExtendedZeroSpeed               bool
}
