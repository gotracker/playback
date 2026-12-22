package machine

import (
	"fmt"

	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/voice"
)

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) OrderStart(ch index.Channel, m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
	if m.ticker.current.Order == 0 {
		c.memory.StartOrder0()
	}

	return nil
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) RowStart(ch index.Channel, m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
	traceChannelOptionalValueResetWithComment(m, ch, "target.ActionTick", c.target.ActionTick, "channel.RowStart")
	c.target.ActionTick.Reset()
	if c.target.OPLPortaPending {
		c.target.OPLPortaPending = false
		if !c.newNote.Pos.IsSet() {
			c.newNote.Period.Set(c.target.PortaPeriod)
		}
	}

	if freqMod, ok := c.cv.(voice.FreqModulator[TPeriod]); ok {
		pd := freqMod.GetPeriodDelta()
		var reset period.Delta
		traceChannelValueChangeWithComment(m, ch, "pd", pd, reset, "channel.RowStart")
		if err := freqMod.SetPeriodDelta(reset); err != nil {
			return err
		}
	}

	if amp, ok := c.cv.(voice.AmpModulator[TGlobalVolume, TMixingVolume, TVolume]); ok && amp.GetVolumeDelta() != 0 {
		if err := amp.SetVolumeDelta(0); err != nil {
			return err
		}
	}

	for _, i := range c.instructions {
		if err := m.DoInstructionRowStart(ch, i); err != nil {
			return err
		}
	}

	if action, set := c.target.ActionTick.Get(); set && action.Action == note.ActionDelay {
		if profile, ok := c.memory.(interface{ IsProTracker() bool }); ok && profile.IsProTracker() && c.target.Inst != nil && !c.cv.IsDone() {
			if inst, present := c.newNote.Inst.Get(); present && inst != nil {
				if err := m.SetChannelSampleRate(ch, inst.SampleRate); err != nil {
					return err
				}

				if amp, ok := c.cv.(voice.AmpModulator[TGlobalVolume, TMixingVolume, TVolume]); ok {
					return amp.SetVolume(inst.GetDefaultVolume())
				}
			}
		}

		return nil
	}

	return c.applyNewNote(ch, m)
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) applyNewNote(ch index.Channel, m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
	info := c.newNote
	c.newNote.Reset()

	if action, set := info.ActionTick.Get(); set && action.Action == note.ActionRetrigger {
		if m.ticker.mode == LoopIT && info.Period.IsSet() {
			var empty TPeriod
			c.target.PortaPeriod = empty
		}

		if c.target.TriggerNNA {
			inst, set := info.Inst.Get()
			if !set {
				inst = c.target.Inst
			}

			c.prepareNewVoice(m, int(ch), inst)
		}
	}

	c.target.TriggerNNA = false
	if inst, set := info.Inst.Get(); set && inst != nil && !info.ActionTick.IsSet() && m.ticker.mode == LoopST3 {
		_, incoming := inst.Inst.(*instrument.OPL2)
		var sounding bool
		if c.target.Inst != nil {
			_, sounding = c.target.Inst.Inst.(*instrument.OPL2)
		}

		if incoming || sounding {
			profile, enabled := c.memory.(interface{ SwapOPLPatch() bool })
			current, available := c.cv.(interface {
				SwapOPLInstrument(*instrument.Instrument[TPeriod, TMixingVolume, TVolume, TPanning]) bool
			})
			if !enabled || !profile.SwapOPLPatch() || !available || !current.SwapOPLInstrument(inst) {
				info.Inst.Reset()
			}
		}
	}

	if tp, set := info.Period.Get(); set {
		if freqMod, ok := c.cv.(voice.FreqModulator[TPeriod]); ok {
			orig := freqMod.GetPeriod()
			traceChannelStateChange(m, ch, "target.Period", orig, tp, "channel.RowStart")
			if err := freqMod.SetPeriod(tp); err != nil {
				return err
			}
		}
	}

	if inst, set := info.Inst.Get(); set {
		if inst != nil && info.NewNoteAction.IsSet() && !info.ActionTick.IsSet() {
			if reset, ok := c.cv.(interface{ ResetInstrumentAutoVibrato() error }); ok {
				if err := reset.ResetInstrumentAutoVibrato(); err != nil {
					return err
				}
			}
		}

		var prev, next instrument.ID
		if c.target.Inst != nil {
			prev = c.target.Inst.GetID()
		}
		if inst != nil {
			next = inst.GetID()
		}

		traceChannelStateChange(m, ch, "target.Inst", prev, next, "channel.RowStart")
		c.target.Inst = inst
	}

	if tpos, set := info.Pos.Get(); set {
		if m.ticker.mode == LoopFT2 && info.Period.IsSet() && c.target.Inst != nil {
			c.target.Finetune = c.target.Inst.GetFinetune()
		}

		traceChannelOptionalValueChangeWithComment(m, ch, "target.Pos", c.target.Pos, tpos, "channel.RowStart")
		c.target.Pos.Set(tpos)
	}

	if ampMod, ok := c.cv.(voice.AmpModulator[TGlobalVolume, TMixingVolume, TVolume]); ok {
		if mv, set := info.MixVol.Get(); set {
			if mv.IsInvalid() {
				return fmt.Errorf("channel[%d] mixing volume out of range: %v", ch, mv)
			}

			orig := ampMod.GetMixingVolume()
			traceChannelValueChangeWithComment(m, ch, "mv", orig, mv, "channel.RowStart")
			if err := ampMod.SetMixingVolume(mv); err != nil {
				return err
			}
		}

		if vol, set := info.Vol.Get(); set {
			if vol.IsInvalid() {
				return fmt.Errorf("channel[%d] volume out of range: %v", ch, vol)
			}

			orig := ampMod.GetVolume()
			if action, set := info.ActionTick.Get(); info.explicitVolume && set && action.Action == note.ActionRetrigger && c.target.Inst != nil && c.target.Inst.Static.LegacySwing {
				if swing, ok := c.cv.(interface{ PrepareVolumeSwing(TVolume) }); ok {
					base := orig
					if info.NewNoteAction.IsSet() {
						base = c.target.Inst.GetDefaultVolume()
					}

					swing.PrepareVolumeSwing(base)
				}
			}

			traceChannelValueChangeWithComment(m, ch, "vol", orig, vol, "channel.RowStart")
			if err := ampMod.SetVolume(vol); err != nil {
				return err
			}

			if info.explicitVolume {
				if ramp, ok := c.cv.(interface{ FastVolumeRamp() }); ok {
					ramp.FastVolumeRamp()
				}
			}
		}
	}

	if pan, set := info.Pan.Get(); set {
		if pan.IsInvalid() {
			return fmt.Errorf("channel[%d] channel pan out of range: %v", ch, pan)
		}

		if panMod, ok := c.cv.(voice.PanModulator[TPanning]); ok {
			orig := panMod.GetPan()
			traceChannelValueChangeWithComment(m, ch, "pan", orig, pan, "channel.RowStart")
			if err := panMod.SetPan(pan); err != nil {
				return err
			}
		}
	}

	if nna, set := info.NewNoteAction.Get(); set {
		traceChannelValueChangeWithComment(m, ch, "nna", c.nna, nna, "channel.RowStart")
		c.nna = nna
	}

	if na, set := info.ActionTick.Get(); set {
		na.Tick = m.ticker.current.Tick
		traceChannelOptionalValueChangeWithComment(m, ch, "target.ActionTick", c.target.ActionTick, na, "channel.RowStart")
		c.target.ActionTick.Set(na)
	}

	if c.target.Pos.IsSet() && !c.target.ActionTick.IsSet() {
		c.target.ActionTick.Set(ActionTick{
			Action: note.ActionRetrigger,
			Tick:   m.ticker.current.Tick,
		})
	}

	return nil
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) Tick(ch index.Channel, m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
	if err := c.restorePortaBase(); err != nil {
		return err
	}

	for _, i := range c.instructions {
		if err := m.DoInstructionTick(ch, i); err != nil {
			return err
		}
	}

	if m.ticker.mode == LoopMOD && c.target.Inst != nil {
		if pcm, ok := c.target.Inst.Inst.(*instrument.PCM[TMixingVolume, TVolume, TPanning]); ok && pcm.InvertLoop != nil {
			if effect, ok := c.memory.(interface{ InvertMODLoop(int, []byte) }); ok {
				effect.InvertMODLoop(m.ticker.current.Tick, pcm.InvertLoop)
			}
		}
	}

	if c.glissando && c.target.PortaActive && c.glissandoTick(m.ticker) {
		if pitch, ok := c.cv.(voice.FreqModulator[TPeriod]); ok {
			base := pitch.GetPeriod()
			c.target.PortaBase.Set(base)
			stepped := glissandoPeriod(m.ms.PeriodConverter, base, c.cv.GetSampleRate(), c.target.Finetune)
			if err := pitch.SetPeriod(stepped); err != nil {
				return err
			}
		}
	}

	if cached, ok := c.cv.(interface{ RefreshFinal() error }); ok {
		return cached.RefreshFinal()
	}

	return nil
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) RowEnd(ch index.Channel, m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
	c.target.PortaActive = false
	if err := c.restorePortaBase(); err != nil {
		return err
	}

	c.newNote.Reset()
	for _, i := range c.instructions {
		if err := m.DoInstructionRowEnd(ch, i); err != nil {
			return err
		}
	}

	var (
		prevID instrument.ID
		curID  instrument.ID
	)
	if c.prev.Inst != nil {
		prevID = c.prev.Inst.GetID()
	}
	if c.target.Inst != nil {
		curID = c.target.Inst.GetID()
	}
	traceChannelStateChange(m, ch, "prev.Inst", prevID, curID, "channel.RowEnd")
	c.prev.Inst = c.target.Inst

	c.prev.Arpeggio.Reset()
	if freqMod, ok := c.cv.(voice.FreqModulator[TPeriod]); ok {
		if base, set := c.target.ArpeggioBase.Get(); set {
			c.prev.Arpeggio.Set(freqMod.GetPeriod())
			c.target.ArpeggioBase.Reset()
			if tuned, ok := c.cv.(interface{ SetArpeggioRatio(float64) }); ok {
				tuned.SetArpeggioRatio(1)
			}

			if err := freqMod.SetPeriod(base); err != nil {
				return err
			}
		}

		var p TPeriod
		if m.ms.Quirks.PreviousPeriodUsesModifiedPeriod {
			var err error
			p, err = freqMod.GetFinalPeriod()
			if err != nil {
				return err
			}
		} else {
			p = freqMod.GetPeriod()
		}

		traceChannelStateChange(m, ch, "prev.Period", c.prev.Period, p, "channel.RowEnd")
		c.prev.Period = p
	}

	if target, set := c.loopTarget.Get(); set {
		c.loopTarget.Reset()
		m.ticker.queueLoop(target)
	}

	return nil
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) OrderEnd(ch index.Channel, m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
	return nil
}
