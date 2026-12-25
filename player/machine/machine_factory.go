package machine

import (
	"fmt"

	"github.com/gotracker/opl2"

	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice"
)

type factory struct {
	accepts func(any) bool
	create  func(song.Data, settings.UserSettings, any, settings.Playback, song.Data, settings.UserSettings) (MachineTicker, error)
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

	entry.create = func(songData song.Data, us settings.UserSettings, value any, playback settings.Playback, source song.Data, original settings.UserSettings) (MachineTicker, error) {
		var m machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]
		m.arpeggios = pitchOps
		m.audio = playback
		m.ms = value.(*config)
		if m.ms == nil {
			return nil, fmt.Errorf("nil machine settings from songdata: %T",
				value)
		}

		m.songData = songData
		m.us = us

		// Apply quirks overrides (user profile or flag overrides)
		msCopy := *m.ms
		msCopy.Quirks = resolveQuirks(msCopy.Quirks, us)
		if skip := msCopy.Quirks.DoNotProcessEffectsOnMutedChannels; skip != m.ms.Quirks.DoNotProcessEffectsOnMutedChannels {
			m.channelOrder = make([]index.Channel, 0, songData.GetNumChannels())
			if err := songData.ForEachChannel(false, func(ch index.Channel) (bool, error) {
				cs := songData.GetChannelSettings(ch)
				if cs.IsEnabled() && !(skip && cs.IsMuted()) {
					m.channelOrder = append(m.channelOrder, ch)
				}

				return true, nil
			}); err != nil {
				return nil, err
			}
		}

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

		m.timing = playback.Timing
		if us.Start.BPM != 0 {
			m.timing.Fraction = 0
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

		m.sampleMix = m.ms.SampleMix(songData, &us)
		master, songLevel := volume.Volume(1), volume.Volume(1)
		if m.audio.Gains.UseSongPreamp(m.sampleMix) || len(us.Cards) > 1 && m.sampleMix == nil {
			mv, err := song.GetMixingVolume[TMixingVolume](songData)
			if err != nil {
				return nil, err
			}

			songLevel = mv.ToVolume()
			if len(us.Cards) < 2 {
				master = m.audio.Gains.Master(songData, m.audio.FM, songLevel)
			}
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

		mpnpc := sys.GetMaxPastNotesPerChannel()
		if m.sampleMix != nil && us.EnableNewNoteActions {
			mpnpc = max(mpnpc, 1)
		}

		if mpnpc > 0 {
			past := channels * mpnpc
			if us.EnableNewNoteActions && m.ms.MaxMixChannels > 0 {
				past = max(0, m.ms.MaxMixChannels-channels)
			}

			m.virtualOutputs = make([]render.Channel[TPeriod], past)
			m.pastNotes = newPastNotes(len(m.virtualOutputs))
		}

		assignments, err := us.CardAssignments(channels)
		if err != nil {
			return nil, err
		}

		budget := us.VoiceBudget
		if len(us.Cards) > 1 {
			m.rack = newCardRack(songData, &us, assignments, m.VoiceSlots())
			for number := range m.rack.cards {
				card := &m.rack.cards[number]
				card.master = 1
				if card.audio.Gains.UseSongPreamp(m.sampleMix) {
					card.master = card.audio.Gains.Master(songData, card.audio.FM, songLevel)
				}
			}

			m.audio.TickSamples = m.rack.cards[0].audio.TickSamples
			if m.rack.limited && budget.MaxPhysical == 0 {
				budget.MaxPhysical = m.VoiceSlots()
			}
		}

		if err := m.pool.prepare(m.VoiceSlots(), budget); err != nil {
			return nil, err
		}

		if err := m.initChannels(); err != nil {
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

		if m.rack != nil && len(m.echoes.slots) != 0 {
			for number := 1; number < len(m.rack.cards); number++ {
				effects := &m.rack.cards[number].effects
				if err := effects.setup(songData, nil, nil, nil); err != nil {
					m.Close()
					return nil, err
				}
			}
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

				clear(m.pool.slots)
				m.pastNotes = newPastNotes(len(m.virtualOutputs))
				m.bpm, m.tempo, m.gv = m.songData.GetInitialBPM(), m.songData.GetInitialTempo(), gv
				m.timing, m.clock = m.audio.Timing, song.TickClock{}
				return m.initChannels()
			}
		}

		return &seekPlayer[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]{machine: &m, source: source, original: original}, nil
	}

	factoryRegistry = append(factoryRegistry, entry)
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) initChannels() error {
	var pcmChannels [settings.MaxCards]int
	for i := range m.channels {
		previousVoice, previousOscillators := m.channels[i].cv, m.channels[i].osc
		clear(m.channels[i : i+1])
		ch := index.Channel(i)
		cs := m.songData.GetChannelSettings(ch)
		audio, card := &m.audio, 0
		if m.rack != nil {
			card = m.rack.assignment[i]
			audio = &m.rack.cards[card].audio
		}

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
			if m.rack != nil {
				return m.rack.cards[card].fm.chip
			}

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
		c.card = card
		c.enabled = cs.IsEnabled()
		c.reverb = m.us.SongReverb
		config := voice.VoiceConfig[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]{
			OPLChannel:         cs.GetOPLChannel(),
			InitialVolume:      initialVolume,
			InitialMixing:      initialMixing,
			PanEnabled:         cs.IsPanEnabled(),
			InitialPan:         initialPan,
			Vol0Optimization:   cs.GetVol0OptimizationSettings(),
			CubicInterpolation: m.us.CubicInterpolation,
			IntegerMixer:       m.sampleMix != nil,
		}

		if route := audio.ChannelPan; route != nil {
			config.FixedPan.Set(route(i))
		}

		if m.sampleMix != nil && !m.us.DisableFT2Ramping {
			config.FT2VolumeRamping = m.sampleMix.FT2VolumeRamping || m.us.Player == settings.PlayerFT209 || m.us.Player == settings.PlayerFT210
		}

		c.cv = m.ms.NewVoice(audio, config)
		c.memory = cs.GetMemory()
		if m.sampleMix != nil {
			if profile, ok := c.memory.(interface{ UseQuarterPeriods() }); ok {
				profile.UseQuarterPeriods()
			}
		}

		if audio.FM == settings.FMOPL3 && cs.GetOPLChannel().IsValid() {
			if profile, ok := c.memory.(interface{ UseOPL3Portamento() }); ok {
				profile.UseOPL3Portamento()
			}
		}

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

		if previousVoice != nil {
			restoreRandomSeed(c.cv, previousVoice)
			for effect, oscillator := range c.osc {
				restoreRandomSeed(oscillator, previousOscillators[effect])
			}
		}

		muted := cs.IsMuted()
		if limit := audio.ChannelLimit; limit > 0 && cs.IsEnabled() && !muted && !cs.GetOPLChannel().IsValid() {
			pcmChannels[card]++
			muted = pcmChannels[card] > limit
		}

		m.SetChannelMute(ch, muted)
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
