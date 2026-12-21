package machine

import (
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/voice"
)

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) releasePlugin(rack *echoSlots) {
	if c.pluginOff[0] != 0 {
		rack.slots[c.pluginSlot].SendMIDI(c.pluginOff)
		c.pluginOff = [3]byte{}
	}
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) DoNoteAction(ch index.Channel, m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
	c.filterAttack = false
	na, set := c.target.ActionTick.Get()
	if !set {
		// assume continue
		return nil
	}

	if na.Tick != m.ticker.current.Tick {
		// not time yet
		return nil
	}

	if na.Action == note.ActionDelay {
		c.target.ActionTick.Reset()
		if err := c.applyNewNote(ch, m); err != nil {
			return err
		}

		na, set = c.target.ActionTick.Get()
		if !set {
			return nil
		}
	}

	// consume the action
	traceChannelOptionalValueResetWithComment(m, ch, "target.ActionTick", c.target.ActionTick, "doNoteAction")
	c.target.ActionTick.Reset()

	if na.Action == note.ActionRetrigger && m.ticker.mode == LoopFT2 && c.target.Inst == nil {
		c.target.Pos.Reset()
		na.Action = note.ActionCut
	}

	switch na.Action {
	case note.ActionCut, note.ActionRelease, note.ActionFadeout, note.ActionRetrigger:
		c.releasePlugin(&m.echoes)
	}

	switch na.Action {
	case note.ActionCut:
		m.actualOutputs[ch].CancelSampleEnd()
		c.cv.Stop()
		return nil

	case note.ActionRelease:
		c.cv.Release()

	case note.ActionFadeout:
		c.cv.Fadeout()

	case note.ActionRetrigger:
		c.cv.Release()
		if inst := c.target.Inst; inst != nil {
			if payload, plugin := inst.GetData().(instrument.Plugin); plugin {
				c.cv.Stop()
				c.pluginSlot = m.echoes.route(int(ch), inst.Static.PluginSlot)
				if c.pluginSlot != 0 {
					midi := byte(ch) & 15
					if payload.MIDIChannel >= 1 && payload.MIDIChannel <= 16 {
						midi = payload.MIDIChannel - 1
					}

					key := min(byte(c.prev.Semitone), 127)
					m.echoes.slots[c.pluginSlot].SendMIDI([3]byte{0x90 | midi, key, 127})
					c.pluginOff = [3]byte{0x80 | midi, key, 0}
				}

				return nil
			}
		}

		if err := c.doSetupInstrument(ch, m); err != nil {
			return err
		}

		c.memory.Retrigger()

		for which, osc := range c.osc {
			if m.ticker.mode != LoopIT || Oscillator(which) == OscillatorVibrato {
				osc.Reset()
			}
		}

		c.cv.Reset()

		m.actualOutputs[ch].BeginNote()
		if source, ok := c.cv.(interface{ PrepareFilterAttack(bool) }); ok {
			c.filterAttack = true
			source.PrepareFilterAttack(m.localFilters)
		}

		c.cv.Attack()

	case note.ActionContinue:
		fallthrough
	default:
		// nothing
	}

	if pitchPanMod, ok := c.cv.(voice.PitchPanModulator[TPanning]); ok {
		pitchPanMod.SetPitchPanNote(c.prev.Semitone)
	}

	if pos, set := c.target.Pos.Get(); set {
		if samp, ok := c.cv.(voice.Sampler); ok {
			prevPos, _ := samp.GetPos()
			traceChannelValueChangeWithComment(m, ch, "pos", prevPos, pos, "DoNoteAction")
			samp.SetPos(pos)
		}
		traceChannelOptionalValueResetWithComment(m, ch, "target.Pos", c.target.Pos, "DoNoteAction")
		c.target.Pos.Reset()
	}

	return nil
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) startPastNote(m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) {
	if !m.canPastNote() || c.cv.IsDone() {
		return
	}

	if c.nna == note.ActionCut {
		c.cv.Stop()
		return
	}

	past := c.cv.Clone(true)
	switch c.nna {
	case note.ActionRelease:
		past.Release()
	case note.ActionFadeout:
		past.Fadeout()
	case note.ActionRetrigger:
		past.Release()
		past.Attack()
	}

	c.addPastNote(m, past)
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) doSetupInstrument(ch index.Channel, m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
	inst := c.target.Inst
	prevInst := c.prev.Inst
	if inst != nil {
		if prevInst != inst || m.ticker.mode == LoopMOD && c.prev.InstrumentNumber != 0 && modSampleChanged(c.cv, c.prev.InstrumentNumber) {
			rc := &m.actualOutputs[ch]
			c.pluginSlot = m.echoes.route(int(ch), inst.Static.PluginSlot)
			info := inst.GetPluginFilterInfo()
			var err error
			rc.PluginFilter, err = m.ms.GetFilterFactory(info.Name, inst.SampleRate, info.Params)
			if err != nil {
				return err
			}

			if err := c.cv.Setup(inst); err != nil {
				return err
			}
		}
	} else {
		c.cv.Stop()
	}

	return nil
}

func modSampleChanged(current voice.Voice, number int) bool {
	playing, ok := current.(interface{ InstrumentNumber() int })
	return ok && playing.InstrumentNumber() != number
}
