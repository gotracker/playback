package machine

import (
	"errors"

	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/player/sampler"
)

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) Tick(s *sampler.Sampler) error {
	if err := validateSampler(s); err != nil {
		return err
	}

	if err := m.Advance(); err != nil {
		return err
	}

	return m.renderCurrent(s)
}

// Advance prepares one tick and leaves its position and effects in place for Render.
func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) Advance() error {
	if err := advancePosition(&m.ticker, m); err != nil {
		return err
	}

	if m.noteAction == nil {
		m.noteAction = m.doChannelNoteAction
		m.channelTick = m.tickChannel
	}

	if err := m.forEachEnabledChannel(m.noteAction); err != nil {
		return err
	}

	if err := m.forEachEnabledChannel(m.channelTick); err != nil {
		return err
	}

	m.age++
	return nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) forEachEnabledChannel(visit func(index.Channel) (bool, error)) error {
	if m.channelOrder == nil {
		return m.songData.ForEachChannel(true, visit)
	}

	for _, ch := range m.channelOrder {
		if next, err := visit(ch); err != nil || !next {
			return err
		}
	}

	return nil
}

func validateSampler(s *sampler.Sampler) error {
	if s == nil {
		return errors.New("sampler is required; call Advance() for sequencing-only")
	}

	if s.OnSpeakers != nil {
		if s.SampleRate <= 0 || mixing.SpeakerMask(s.Mixer().Channels) == 0 || s.Stereo != nil || s.OnGenerate != nil || s.OnStereo != nil {
			return errors.New("speaker output requires a valid speaker layout and no other output callbacks")
		}
	} else if s.Stereo != nil {
		if s.Mixer().Channels != 2 || s.OnGenerate != nil || s.SampleRate <= 0 {
			return errors.New("direct stereo requires two channels, a positive sample rate and nil OnGenerate")
		}
	} else if s.SampleRate <= 0 || s.GetPanMixer() == nil {
		return errors.New("premix requires a positive sample rate and 1, 2 or 4 channels")
	}

	return nil
}

// Render produces audio for the current state using the provided sampler.
func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) Render(s *sampler.Sampler) error {
	if err := validateSampler(s); err != nil {
		return err
	}

	return m.renderCurrent(s)
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) renderCurrent(s *sampler.Sampler) error {
	if s.OnSpeakers != nil && m.rack == nil {
		m.rack = singleCardRack(m.audio, m.us.Platform, m.VoiceSlots())
		for _, synth := range m.hardwareSynths {
			if active, ok := synth.(opl2Synth); ok && active.chip == m.opl2 {
				m.rack.cards[0].fm = active
				break
			}
		}
	}

	if err := m.prepareSynths(s); err != nil {
		return err
	}

	premix, err := m.render(s)
	if err != nil {
		return err
	}

	if s.OnGenerate != nil {
		s.OnGenerate(premix)
	}

	return nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) doChannelNoteAction(ch index.Channel) (bool, error) {
	err := m.channels[ch].DoNoteAction(ch, m)
	return err == nil, err
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) tickChannel(ch index.Channel) (bool, error) {
	current := &m.channels[ch]
	if err := current.Tick(ch, m); err != nil {
		return false, err
	}

	current.updatePastNotes(m)
	return true, nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) onOrderStart() error {
	m.sharedLoop = patternLoop{}
	return m.forEachEnabledChannel(func(ch index.Channel) (bool, error) {
		c := &m.channels[ch]
		if err := c.OrderStart(ch, m); err != nil {
			return false, err
		}
		return true, nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) onRowStart() error {
	rowData, err := m.getRowData()
	if err != nil {
		return err
	}

	m.rowStringer = nil
	if !m.us.SkipRowText || m.us.Tracer != nil {
		m.rowStringer = m.songData.GetRowRenderStringer(rowData, len(m.channels), m.us.LongChannelOutput)
	}

	if m.us.Tracer != nil && m.rowStringer != nil {
		trace(m, m.rowStringer.String())
	}

	if err := m.singleRowRowStart(); err != nil {
		return err
	}

	if err := m.updateInstructions(rowData); err != nil {
		return err
	}

	if m.channelStart == nil {
		m.channelStart = m.startChannelRow
	}

	return m.forEachEnabledChannel(m.channelStart)
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) startChannelRow(ch index.Channel) (bool, error) {
	err := m.channels[ch].RowStart(ch, m)
	return err == nil, err
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) endChannelRow(ch index.Channel) (bool, error) {
	err := m.channels[ch].RowEnd(ch, m)
	return err == nil, err
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) onRowEnd() error {
	if m.channelEnd == nil {
		m.channelEnd = m.endChannelRow
	}

	if err := m.forEachEnabledChannel(m.channelEnd); err != nil {
		return err
	}

	for slot := range m.VoiceSlots() {
		if current := m.voiceChannel(slot).GetVoice(); current != nil {
			if err := current.RowEnd(); err != nil {
				return err
			}
		}
	}

	return nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) onOrderEnd() error {
	return m.forEachEnabledChannel(func(ch index.Channel) (bool, error) {
		c := &m.channels[ch]
		if err := c.OrderEnd(ch, m); err != nil {
			return false, err
		}
		return true, nil
	})
}
