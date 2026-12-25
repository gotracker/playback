package machine

import (
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/voice"
)

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) MIDIMacroValue(ch index.Channel, token byte) byte {
	if int(ch) < 0 || int(ch) >= len(m.channels) {
		return 0
	}

	current := &m.channels[ch]
	inst := current.target.Inst
	switch token {
	case 'h':
		return byte(ch) & 127
	case 'c':
		if inst == nil {
			return 0
		}

		number := inst.Static.MIDIChannel
		if payload, ok := inst.GetData().(instrument.Plugin); ok {
			number = payload.MIDIChannel
		}

		if number >= 1 && number <= 16 {
			return number - 1
		}

		return byte(ch) & 15
	case 'n':
		return min(byte(current.prev.Semitone), 127)
	case 'p':
		if inst != nil && inst.Static.MIDIProgram != 0 {
			return (inst.Static.MIDIProgram - 1) & 127
		}

	case 'a', 'b':
		if inst != nil && inst.Static.MIDIBank != 0 {
			bank := inst.Static.MIDIBank - 1
			if token == 'a' {
				bank >>= 7
			}

			return byte(bank) & 127
		}

	case 'o':
		if source, ok := current.memory.(interface{ MIDIOffset() byte }); ok {
			return source.MIDIOffset()
		}

	case 'm':
		if source, ok := current.cv.(interface{ GetPos() (sampling.Pos, error) }); ok {
			if pos, err := source.GetPos(); err == nil && pos.IsReverse() {
				return 1
			}
		}

	case 'v', 'u':
		level, _ := m.GetChannelVolume(ch)
		gain := level.ToVolume()
		if token == 'u' {
			if source, ok := current.cv.(interface{ GetFinalVolume() volume.Volume }); ok {
				gain = source.GetFinalVolume()
			}
		}

		return byte(min(max(gain*m.gv.ToVolume()*128, 1), 127))
	case 'x', 'y':
		pan, _ := m.GetChannelPan(ch)
		pos := pan.ToPosition()
		if token == 'y' {
			if source, ok := current.cv.(interface{ GetFinalPan() panning.Position }); ok {
				pos = source.GetFinalPan()
			}
		}

		return byte(min(max(panning.FromStereoPosition(pos, 0, 255)+0.5, 0), 255)) >> 1
	}

	return 0
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) tunePlugin(rack *echoSlots, target, ticks int) {
	const center = 0x8000
	c.pluginTuning += (target - c.pluginTuning) / max(ticks, 1)
	bend := (c.pluginTuning + center) >> 2
	midi := c.pluginOff[0] & 15
	rack.slots[c.pluginSlot].SendMIDI([3]byte{0xe0 | midi, byte(bend & 127), byte(bend >> 7)})
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) releasePlugin(rack *echoSlots) {
	if c.pluginOff[0] != 0 {
		rack.slots[c.pluginSlot].SendMIDI(c.pluginOff)
		if c.pluginTuning != 0 {
			c.tunePlugin(rack, 0, 1)
		}

		c.pluginOff = [3]byte{}
	}
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) DoNoteAction(ch index.Channel, m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
	c.noteAttack = false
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
	case note.ActionCut:
		return m.ChannelStop(ch)
	case note.ActionRelease, note.ActionFadeout, note.ActionRetrigger:
		c.releasePlugin(&m.echoes)
	}

	switch na.Action {
	case note.ActionRelease:
		c.cv.Release()

	case note.ActionFadeout:
		c.cv.Fadeout()

	case note.ActionRetrigger:
		if m.ticker.mode == LoopIT {
			m.transferOffset(int(ch), m.actualOutputs[ch].TakeStereoOffset())
		}

		c.cv.Release()
		if inst := c.target.Inst; inst != nil {
			override := m.us.InstrumentRoutes[c.prev.InstrumentNumber]
			if _, plugin := inst.GetData().(instrument.Plugin); plugin || override != 0 {
				c.cv.Stop()
				c.target.Pos.Reset()

				if override == 0 {
					override = inst.Static.PluginSlot
				}

				c.pluginSlot = m.echoes.route(int(ch), override)
				if c.pluginSlot != 0 && !c.cv.IsMuted() {
					level, err := m.GetChannelVolume(ch)
					if err != nil {
						return err
					}

					velocity := byte(min(max(level.ToVolume()*128+0.5, 0), 127))
					midi := m.MIDIMacroValue(ch, 'c')
					_, mapped := m.instrumentSource(c.card).GetInstrument(c.prev.InstrumentNumber, c.prev.Semitone)
					key := min(byte(mapped), 127)
					m.echoes.slots[c.pluginSlot].SendMIDI([3]byte{0x90 | midi, key, velocity})
					if velocity != 0 {
						c.noteAttack = true
						c.pluginOff = [3]byte{0x80 | midi, key, 0}
					}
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

		if err := c.cv.Reset(); err != nil {
			return err
		}

		m.actualOutputs[ch].BeginNote()
		c.noteAttack = true
		if source, ok := c.cv.(interface{ PrepareFilterAttack(bool) }); ok {
			source.PrepareFilterAttack(m.localFilters)
		}

		c.cv.Attack()

	case note.ActionContinue:
		fallthrough
	default:
		// nothing
	}

	if pitchPanMod, ok := c.cv.(voice.PitchPanModulator[TPanning]); ok {
		if err := pitchPanMod.SetPitchPanNote(c.prev.Semitone); err != nil {
			return err
		}
	}

	if pos, set := c.target.Pos.Get(); set {
		if samp, ok := c.cv.(voice.Sampler); ok {
			prevPos, _ := samp.GetPos()
			traceChannelValueChangeWithComment(m, ch, "pos", prevPos, pos, "DoNoteAction")
			if err := samp.SetPos(pos); err != nil {
				return err
			}
		}
		traceChannelOptionalValueResetWithComment(m, ch, "target.Pos", c.target.Pos, "DoNoteAction")
		c.target.Pos.Reset()
	}

	return nil
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) startPastNote(m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning], slot int) {
	if !m.canPastNote() || c.cv.IsDone() {
		return
	}

	if source, ok := c.cv.(interface{ SilentPastNote() bool }); ok && source.SilentPastNote() {
		if ramp := mixing.VoiceRamp(c.cv); ramp != nil && m.actualOutputs[slot].TailFrames() == 0 {
			m.transferOffset(slot, ramp.LastFrame())
		}

		c.cv.Stop()
		return
	}

	if c.nna == note.ActionCut {
		if m.sampleMix != nil {
			c.rampPastNote(m)
		}

		c.cv.Stop()
		return
	}

	if source, ok := c.cv.(interface{ CloneBackground(voice.Voice) voice.Voice }); ok {
		entry := m.selectPastNote()
		m.virtualOutputs[entry.slot].StopVoice()
		entry.reusable = source.CloneBackground(entry.reusable)
		c.playPastNote(m, entry, entry.reusable)
		return
	}

	c.addPastNote(m, c.cv.Clone(true))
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
