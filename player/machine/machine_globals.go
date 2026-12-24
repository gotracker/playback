package machine

import (
	"errors"
	"fmt"

	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/song"
)

type globals[TGlobalVolume Volume] struct {
	bpm    int
	tempo  int
	timing song.Timing
	clock  song.TickClock

	gv    TGlobalVolume // global volume
	mv    volume.Volume // mixing volume
	synv  volume.Volume // synth volume
	sampv volume.Volume // sample volume

	sharedLoop   patternLoop
	localFilters bool
	surroundPan  bool
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetSurroundPan(enabled bool) {
	m.surroundPan = enabled
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetLocalFilters(enabled bool) {
	m.localFilters = enabled
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetTempo(tempo int) error {
	if tempo == 0 {
		return errors.New("tempo cannot be 0")
	}

	traceValueChangeWithComment(m, "tempo", m.tempo, tempo, "SetTempo")
	m.tempo = tempo

	return nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetBPM(bpm int) error {
	if bpm == 0 {
		return errors.New("bpm cannot be 0")
	}

	traceValueChangeWithComment(m, "bpm", m.bpm, bpm, "SetBPM")
	m.bpm = bpm
	m.timing.Fraction = 0

	return nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SlideBPM(add int) error {
	if add == 0 {
		return nil
	}

	const legacyLimit = 255
	limit := legacyLimit
	if m.audio.Timing.Extended() || m.bpm > legacyLimit || m.songData != nil && m.songData.GetInitialBPM() > legacyLimit {
		limit = song.MaxExtendedBPM
	}

	next := m.bpm + add
	bpm := min(max(next, 32), limit)
	if next < 32 || next >= limit {
		m.timing.Fraction = 0
	}

	traceValueChangeWithComment(m, "bpm", m.bpm, bpm, "SlideBPM")
	m.bpm = bpm

	return nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetGlobalVolume(v TGlobalVolume) error {
	if v.IsInvalid() {
		return fmt.Errorf("global volume out of range: %v", v)
	}

	traceValueChangeWithComment(m, "gv", m.gv, v, "SetGlobalVolume")
	m.gv = v

	return nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SlideGlobalVolume(multiplier, add float32) error {
	v, err := slideValue(m.gv, multiplier, add, "global volume")
	if err != nil {
		return err
	}

	traceValueChangeWithComment(m, "gv", m.gv, v, "SlideGlobalVolume")
	m.gv = v
	return nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetMixingVolume(v volume.Volume) error {
	if v < 0 || v > 1 {
		return fmt.Errorf("mixing volume out of range: %v", v)
	}

	traceValueChangeWithComment(m, "mv", m.mv, v, "SetMixingVolume")
	m.mv = v

	return nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetSynthVolume(v volume.Volume) error {
	if v < 0 || v > 1 {
		return fmt.Errorf("synth volume out of range: %v", v)
	}

	traceValueChangeWithComment(m, "synv", m.synv, v, "SetSynthVolume")
	m.synv = v

	return nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetSampleVolume(v volume.Volume) error {
	if v < 0 || v > 1 {
		return fmt.Errorf("sample volume out of range: %v", v)
	}

	traceValueChangeWithComment(m, "sampv", m.sampv, v, "SetSampleVolume")
	m.sampv = v

	return nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetOrder(o index.Order) error {
	m.ticker.patternStart = 0
	if m.ticker.mode == LoopFT2 || m.ticker.mode == LoopMOD {
		m.ticker.next.row.Reset()
	}

	traceOptionalValueChangeWithComment(m, "nextOrder", m.ticker.next.order, o, "SetOrder")
	m.ticker.next.order.Set(o)

	return nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetRow(r index.Row, breakOrder bool) error {
	if breakOrder {
		m.ticker.patternStart = 0
	}

	rb := tickerRowBreak{
		row:        r,
		breakOrder: breakOrder,
	}

	traceOptionalValueChangeWithComment(m, "nextRow", m.ticker.next.row, rb, "SetRow")
	m.ticker.next.row.Set(rb)

	return nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetFilterOnAllChannelsByFilterName(name string, enabled bool, params any) error {
	var handled [settings.MaxCards]bool
	if m.rack != nil {
		allHandled := true
		for card := range m.rack.cards {
			handled[card] = m.rack.cards[card].audio.SetFilter(nil, name, enabled, params)
			allHandled = allHandled && handled[card]
		}

		if allHandled {
			return nil
		}
	} else if m.audio.SetFilter(nil, name, enabled, params) {
		return nil
	}

	cr := m.songData.GetSystem().GetCommonRate()
	return m.forEachEnabledChannel(func(ch index.Channel) (bool, error) {
		audio := &m.audio
		if m.rack != nil {
			card := m.rack.assignment[ch]
			if handled[card] {
				return true, nil
			}

			audio = &m.rack.cards[card].audio
		}

		output := &m.actualOutputs[ch]
		if audio.SetFilter(output.OutputFilter, name, enabled, params) {
			return true, nil
		}

		if enabled {
			filt, err := m.ms.GetFilterFactory(name, cr, params)
			if err != nil {
				return false, err
			}

			output.OutputFilter = filt
		} else {
			output.OutputFilter = nil
		}

		return true, nil
	})
}
