package machine

import (
	"fmt"

	"github.com/gotracker/opl2"

	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice"
)

type factory struct {
	accepts func(any) bool
	create  func(song.Data, settings.UserSettings, any, bool) (MachineTicker, error)
}

var factoryRegistry []factory

func factoryFor(config any) *factory {
	for index := range factoryRegistry {
		if factoryRegistry[index].accepts(config) {
			return &factoryRegistry[index]
		}
	}

	return nil
}

func RegisterMachine[TPeriod Period, TGlobalVolume, TMixingVolume, TVolume Volume, TPanning Panning](ms *settings.MachineSettings[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) {
	if factoryFor(ms) != nil {
		panic(fmt.Sprintf("attempted to re-register factory for %T", ms))
	}

	type config = settings.MachineSettings[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]
	pitchOps := arpeggiosFor[TPeriod]()
	var entry factory
	entry.accepts = func(value any) bool {
		_, ok := value.(*config)
		return ok
	}

	entry.create = func(songData song.Data, us settings.UserSettings, value any, rhythm bool) (MachineTicker, error) {
		var m machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]
		m.arpeggios = pitchOps
		m.opl2Rhythm = rhythm
		m.ms = value.(*config)
		if m.ms == nil {
			return nil, fmt.Errorf("nil machine settings from songdata: %T",
				value)
		}

		m.songData = songData
		if provider, ok := songData.(interface{ GetMixProfile() panning.MixProfile }); ok && us.MixProfile == panning.Default {
			us.MixProfile = provider.GetMixProfile()
		}

		originalMix := us.MixProfile == panning.Original
		us.MixProfile = us.MixProfile.Resolve(us.SoftPanning)
		m.us = us
		var resampler *sampling.Resampler
		if provider, ok := songData.(interface{ GetResampler() *sampling.Resampler }); ok {
			resampler = provider.GetResampler()
		}

		if resampler == nil {
			resampler = us.Resampler
			if source, ok := songData.(interface{ IsAmiga() bool }); ok && source.IsAmiga() && us.Paula != sampling.PaulaOff && us.Paula <= sampling.PaulaAuto {
				m.paula = &sampling.PaulaSettings{Model: us.Paula}
			}
		}

		if source, ok := songData.(interface{ UsesSoundBlasterFilter() bool }); ok && us.SoundBlasterFilter && source.UsesSoundBlasterFilter() {
			m.soundBlaster = new(soundBlasterMix)
		}

		// Apply quirks overrides (user profile or flag overrides)
		msCopy := *m.ms
		msCopy.Quirks = resolveQuirks(msCopy.Quirks, us)
		m.ms = &msCopy

		order := songData.GetInitialOrder()
		if o, set := us.Start.Order.Get(); set {
			order = index.Order(o)
		}

		var row index.Row
		if r, set := us.Start.Row.Get(); set {
			row = index.Row(r)
		}

		sys := songData.GetSystem()

		bpm := songData.GetInitialBPM()
		if us.Start.BPM != 0 {
			bpm = us.Start.BPM
		}

		tempo := songData.GetInitialTempo()
		if us.Start.Tempo != 0 {
			tempo = us.Start.Tempo
		}

		if err := m.SetBPM(bpm); err != nil {
			return nil, err
		}

		if err := m.SetTempo(tempo); err != nil {
			return nil, err
		}

		gv, err := song.GetGlobalVolume[TGlobalVolume](songData)
		if err != nil {
			return nil, err
		}

		if err := m.SetGlobalVolume(gv); err != nil {
			return nil, err
		}

		if provider, ok := songData.(interface{ GetSampleMix() *song.SampleMix }); ok {
			m.sampleMix = provider.GetSampleMix()
		}

		master := volume.Volume(1)
		if m.sampleMix == nil {
			mv, err := song.GetMixingVolume[TMixingVolume](songData)
			if err != nil {
				return nil, err
			}

			master = mv.ToVolume()
		}

		if err := m.SetMixingVolume(master); err != nil {
			return nil, err
		}

		channels := songData.GetNumChannels()

		m.channels = make([]channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning], channels)
		m.actualOutputs = make([]render.Channel[TPeriod], channels)
		if us.SongReverb {
			m.echoes.enablePlate(us.SongReverbDepth)
		}

		m.opl2Enabled = songData.IsOPL2Enabled()

		mpnpc := sys.GetMaxPastNotesPerChannel()
		if mpnpc > 0 {
			past := channels * mpnpc
			if us.EnableNewNoteActions && m.ms.MaxMixChannels > 0 {
				past = max(0, m.ms.MaxMixChannels-channels)
			}

			m.virtualOutputs = make([]render.Channel[TPeriod], past)
			m.pastNotes = newPastNotes(len(m.virtualOutputs))
		}

		if err := m.pool.prepare(m.VoiceSlots(), us.VoiceBudget); err != nil {
			return nil, err
		}

		if err := m.initChannels(resampler, originalMix); err != nil {
			return nil, err
		}

		var restart index.Order
		if sequence, ok := songData.(interface{ GetRestartOrder() index.Order }); ok && int(sequence.GetRestartOrder()) < len(songData.GetOrderList()) {
			restart = sequence.GetRestartOrder()
		}

		if err := m.echoes.setup(songData, us.MissingPlugin, us.VST2Host, us.SlotHost); err != nil {
			m.Close()
			return nil, err
		}

		if err := initTick(&m.ticker, &m, tickerSettings{
			InitialOrder:          order,
			InitialRow:            row,
			SongLoopStartingOrder: restart,
			SongLoopCount:         us.SongLoopCount,
			PlayUntilOrder:        us.PlayUntil.Order,
			PlayUntilRow:          us.PlayUntil.Row,
		}); err != nil {
			m.Close()
			return nil, err
		}

		if us.ITAllSubsongs && us.SongLoopCount == 0 && m.ticker.mode == LoopIT {
			m.ticker.resetSubsong = func() error {
				for slot := range m.virtualOutputs {
					m.virtualOutputs[slot].StopVoice()
					m.virtualOutputs[slot].BeginNote()
				}

				for slot := range m.channels {
					m.channels[slot].releasePlugin(&m.echoes)
				}

				clear(m.channels)
				clear(m.pool.slots)
				m.pastNotes = newPastNotes(len(m.virtualOutputs))
				m.bpm, m.tempo, m.gv = m.songData.GetInitialBPM(), m.songData.GetInitialTempo(), gv
				return m.initChannels(resampler, originalMix)
			}
		}

		return &m, nil
	}

	factoryRegistry = append(factoryRegistry, entry)
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) initChannels(resampler *sampling.Resampler, originalMix bool) error {
	for i := range m.channels {
		ch := index.Channel(i)
		cs := m.songData.GetChannelSettings(ch)

		rc := &m.actualOutputs[ch]
		rc.OutputFilter = nil

		if cs.IsDefaultFilterEnabled() {
			info := cs.GetDefaultFilterInfo()
			filt, err := m.ms.GetFilterFactory(info.Name, m.songData.GetSystem().GetCommonRate(), info.Params)
			if err != nil {
				return err
			}

			rc.OutputFilter = filt
		}

		rc.GetOPL2Chip = func() *opl2.Chip {
			return m.opl2
		}

		initialVolume, err := song.GetChannelInitialVolume[TVolume](cs)
		if err != nil {
			return err
		}

		initialMixing, err := song.GetChannelMixingVolume[TMixingVolume](cs)
		if err != nil {
			return err
		}

		initialPan, err := song.GetChannelInitialPanning[TPanning](cs)
		if err != nil {
			return err
		}

		rc.GlobalVolume = volume.Volume(1)

		c := &m.channels[ch]
		c.enabled = cs.IsEnabled()
		c.reverb = m.us.SongReverb
		c.cv = m.ms.VoiceFactory.NewVoice(voice.VoiceConfig[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]{
			PC:                 m.ms.PeriodConverter,
			OPLChannel:         cs.GetOPLChannel(),
			InitialVolume:      initialVolume,
			InitialMixing:      initialMixing,
			PanEnabled:         cs.IsPanEnabled(),
			InitialPan:         initialPan,
			Vol0Optimization:   cs.GetVol0OptimizationSettings(),
			CubicInterpolation: m.us.CubicInterpolation,
			IntegerMixer:       m.sampleMix != nil,
			OriginalMix:        originalMix,
			Resampler:          resampler,
			Paula:              m.paula,
		})
		c.memory = cs.GetMemory()
		rc.StartVoice(c.cv, func() {}) // can't remove this channel, as it's hard-wired into actual
		c.target.ActionTick.Reset()

		c.nna = note.ActionCut
		if c.osc[OscillatorVibrato], err = m.ms.GetVibratoFactory(); err != nil {
			return err
		}

		if c.osc[OscillatorTremolo], err = m.ms.GetTremoloFactory(); err != nil {
			return err
		}

		if c.osc[OscillatorPanbrello], err = m.ms.GetPanbrelloFactory(); err != nil {
			return err
		}

		m.SetChannelMute(ch, cs.IsMuted())
		m.SetChannelMixingVolume(ch, initialMixing)
		m.SetChannelVolume(ch, initialVolume)
		m.SetChannelPan(ch, initialPan)
		if initial, ok := cs.(interface{ IsSurround() bool }); ok && initial.IsSurround() {
			if err := m.SetChannelSurround(ch, true); err != nil {
				return err
			}
		}
	}

	return nil
}
