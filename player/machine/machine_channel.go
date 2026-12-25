package machine

import (
	"errors"
	"fmt"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/oscillator"
	"github.com/gotracker/playback/voice/types"
)

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) canPastNote() bool {
	return m.us.EnableNewNoteActions && len(m.virtualOutputs) > 0
}

func withChannel[TPeriod Period, TGlobalVolume, TMixingVolume, TVolume Volume, TPanning Panning](m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning], ch index.Channel, fn func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error) error {
	c, err := m.getChannel(ch)
	if err != nil {
		return err
	}

	return fn(c)
}

func withChannelReturningValue[TPeriod Period, TGlobalVolume, TMixingVolume, TVolume Volume, TPanning Panning, T any](m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning], ch index.Channel, fn func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) (T, error)) (T, error) {
	c, err := m.getChannel(ch)
	if err != nil {
		var empty T
		return empty, err
	}

	return fn(c)
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) GetChannelMemory(ch index.Channel) (song.ChannelMemory, error) {
	return withChannelReturningValue(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) (song.ChannelMemory, error) {
		return c.memory, nil
	})
}

func GetChannelMemory[TMemory song.ChannelMemory, TPeriod Period, TGlobalVolume, TMixingVolume, TVolume Volume, TPanning Panning](m Machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning], ch index.Channel) (TMemory, error) {
	chMem, err := m.GetChannelMemory(ch)
	if err != nil {
		var empty TMemory
		return empty, err
	}

	mem, ok := chMem.(TMemory)
	if !ok {
		var empty TMemory
		return empty, errors.New("could not convert channel memory type")
	}

	return mem, nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) IsChannelMuted(ch index.Channel) (bool, error) {
	return withChannelReturningValue(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) (bool, error) {
		return c.cv.IsMuted(), nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelMute(ch index.Channel, muted bool) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		prevMute := c.cv.IsMuted()
		traceChannelValueChangeWithComment(m, ch, "mute", prevMute, muted, "SetChannelMute")
		if err := c.cv.SetMuted(muted); err != nil {
			return err
		}

		if muted && !prevMute {
			c.releasePlugin(&m.echoes)
		}

		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) ApplyChannelGain(ch index.Channel, amount int, absolute bool) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if gain, ok := c.cv.(interface{ ApplyChannelGain(int, bool) }); ok {
			gain.ApplyChannelGain(amount, absolute)
		}

		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelMixingVolume(ch index.Channel, v TMixingVolume) error {
	if v.IsInvalid() {
		return fmt.Errorf("channel[%d] mixing volume out of range: %v",
			ch,
			v)
	}

	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if ampMod, ok := c.cv.(voice.AmpModulator[TGlobalVolume, TMixingVolume, TVolume]); ok {
			mv := ampMod.GetMixingVolume()
			traceChannelValueChangeWithComment(m, ch, "mv", mv, v, "SetChannelMixingVolume")
			return ampMod.SetMixingVolume(v)
		}

		return nil
	})
}

func (m machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) GetChannelPeriod(ch index.Channel) (TPeriod, error) {
	return withChannelReturningValue(&m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) (TPeriod, error) {
		if freqMod, ok := c.cv.(voice.FreqModulator[TPeriod]); ok {
			return freqMod.GetPeriod(), nil
		}

		var empty TPeriod
		return empty, nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelSampleRate(ch index.Channel, rate frequency.Frequency) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if tuned, ok := c.cv.(interface{ SetSampleRate(frequency.Frequency) }); ok {
			tuned.SetSampleRate(rate)
		}

		if m.ticker.mode == LoopST3 {
			if pitch, ok := c.cv.(voice.FreqModulator[TPeriod]); ok && !pitch.GetPeriod().IsInvalid() {
				return pitch.SetPeriod(m.periodAtRate(note.Normal(c.prev.Semitone), rate))
			}
		}

		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelMicroTuning(ch index.Channel, target, depth, ticks int) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if c.pluginOff[0] != 0 {
			c.tunePlugin(&m.echoes, target, ticks)
			return nil
		}

		if tuned, ok := c.cv.(interface{ SetMicroTuning(int, int, int) }); ok {
			tuned.SetMicroTuning(target, depth, ticks)
		}

		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelFinetune(ch index.Channel, fine note.Finetune) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if m.ticker.mode == LoopIT {
			inst, pending := c.newNote.Inst.Get()
			if !pending {
				inst = c.target.Inst
			}

			var tuned bool
			if action, set := c.newNote.ActionTick.Get(); set && action.Action == note.ActionRetrigger {
				tuned = m.hasInstrumentTuning(c.card, c.prev.InstrumentNumber)
			} else {
				tuned = m.hasInstrumentTuning(c.card, c.playing.instrument) && !c.cv.IsDone()
			}

			if tuned {
				return errors.New("MPTM: tuned finetune (S2x) is unsupported")
			}

			if inst != nil {
				inst.SetFinetune(fine)
			}

			return nil
		}

		tuned, ok := m.ms.PeriodConverter.(finetuneConverter[TPeriod])
		if !ok || c.target.Inst == nil {
			return nil
		}

		c.target.Finetune = fine
		key := int(c.prev.Semitone) + int(c.target.Inst.Static.RelativeNoteNumber)
		return m.SetChannelPeriod(ch, tuned.GetPeriodWithFinetune(key, fine))
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelPeriod(ch index.Channel, p TPeriod) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if freqMod, ok := c.cv.(voice.FreqModulator[TPeriod]); ok {
			tp := freqMod.GetPeriod()
			traceChannelStateChange(m, ch, "target.Period", tp, p, "SetChannelPeriod")
			return freqMod.SetPeriod(p)
		}

		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelPeriodDelta(ch index.Channel, d period.Delta) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if m.hasChannelTuning(c) {
			return errors.New("MPTM: tuned vibrato is unsupported")
		}

		if freqMod, ok := c.cv.(voice.FreqModulator[TPeriod]); ok {
			pd := freqMod.GetPeriodDelta()
			traceChannelValueChangeWithComment(m, ch, "pd", pd, d, "SetChannelPeriodDelta")
			if vibrato, ok := c.cv.(interface{ SetVibratoDelta(period.Delta) error }); ok {
				return vibrato.SetVibratoDelta(d)
			}

			return freqMod.SetPeriodDelta(d)
		}

		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) GetChannelInstrument(ch index.Channel) (*instrument.Instrument[TPeriod, TMixingVolume, TVolume, TPanning], error) {
	return withChannelReturningValue(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) (*instrument.Instrument[TPeriod, TMixingVolume, TVolume, TPanning], error) {
		return c.target.Inst, nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelInstrumentByID(ch index.Channel, i int) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		var oldID int
		if c.target.Inst != nil {
			oldID, _ = c.target.Inst.GetID().GetIndexAndSample()
		}

		traceChannelValueChangeWithComment(m, ch, "target.Inst", oldID, i, "SetChannelInstrumentByID")
		inst, _ := m.instrumentSource(c.card).GetInstrument(i, c.prev.Semitone)
		var ok bool
		c.target.Inst, ok = inst.(*instrument.Instrument[TPeriod, TMixingVolume, TVolume, TPanning])
		if !ok {
			return errors.New("could not convert instrument to pointer type")
		}

		return nil
	})
}

func (m machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) GetChannelVolume(ch index.Channel) (TVolume, error) {
	return withChannelReturningValue(&m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) (TVolume, error) {
		if ampMod, ok := c.cv.(voice.AmpModulator[TGlobalVolume, TMixingVolume, TVolume]); ok {
			return ampMod.GetVolume(), nil
		}

		var empty TVolume
		return empty, nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelVolume(ch index.Channel, v TVolume) error {
	if v.IsInvalid() {
		return fmt.Errorf("channel[%d] volume out of range: %v", ch, v)
	}

	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		traceChannelOptionalValueChangeWithComment(m, ch, "newNote.Vol", c.newNote.Vol, v, "SetChannelVolume")
		c.newNote.Vol.Set(v)
		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelVolumeDelta(ch index.Channel, d types.VolumeDelta) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if ampMod, ok := c.cv.(voice.AmpModulator[TGlobalVolume, TMixingVolume, TVolume]); ok {
			vd := ampMod.GetVolumeDelta()
			traceChannelValueChangeWithComment(m, ch, "vd", vd, d, "SetChannelVolumeDelta")
			return ampMod.SetVolumeDelta(d)
		}

		return nil
	})
}

func (m machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) GetChannelPan(ch index.Channel) (TPanning, error) {
	return withChannelReturningValue(&m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) (TPanning, error) {
		if panMod, ok := c.cv.(voice.PanModulator[TPanning]); ok {
			return panMod.GetPan(), nil
		}
		return types.GetPanDefault[TPanning](), nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelPan(ch index.Channel, pan TPanning) error {
	if pan.IsInvalid() {
		return fmt.Errorf("channel[%d] channel pan out of range: %v", ch, pan)
	}

	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if panMod, ok := c.cv.(voice.PanModulator[TPanning]); ok {
			orig := panMod.GetPan()
			traceChannelValueChangeWithComment(m, ch, "pan", orig, pan, "SetChannelPan")
			action, pending := c.newNote.ActionTick.Get()
			if (m.ticker.mode == LoopIT || m.ticker.mode == LoopST3) && !c.cv.IsDone() && (!pending || action.Action == note.ActionRelease) {
				if ramp, ok := c.cv.(interface{ FastVolumeRamp() }); ok {
					ramp.FastVolumeRamp()
				}
			}

			if m.ticker.mode == LoopIT || m.ticker.mode == LoopFT2 {
				if c.surround && !m.surroundPan {
					if err := m.SetChannelSurround(ch, false); err != nil {
						return err
					}
				}

				if err := panMod.SetPanDelta(0); err != nil {
					return err
				}

				if c.newNote.Pan.IsSet() || pending {
					c.newNote.Pan.Set(pan)
					return nil
				}
			}

			return panMod.SetPan(pan)
		}

		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelPanningDelta(ch index.Channel, d types.PanDelta) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if panMod, ok := c.cv.(voice.PanModulator[TPanning]); ok {
			orig := panMod.GetPanDelta()
			traceChannelValueChangeWithComment(m, ch, "delta", orig, d, "SetChannelPanningDelta")
			return panMod.SetPanDelta(d)
		}

		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelSurround(ch index.Channel, enabled bool) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		traceChannelValueChangeWithComment(m, ch, "surround", c.surround, enabled, "SetChannelSurround")
		c.surround = enabled
		if source, ok := c.cv.(interface{ SetSurround(bool) }); ok {
			source.SetSurround(enabled)
		}

		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelITFilterMode(ch index.Channel, highpass, extended bool) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if source, ok := c.cv.(interface{ SetITFilterMode(bool, bool) }); ok {
			source.SetITFilterMode(highpass, extended)
		}

		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelITFilter(ch index.Channel, cutoff, resonance uint8, extended bool) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if source, ok := c.cv.(interface {
			SetITFilter(uint8, uint8, bool, bool)
		}); ok {
			source.SetITFilter(cutoff, resonance, extended, c.noteAttack)
		}

		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelFilter(ch index.Channel, f filter.Filter) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		traceChannelStateChange(m, ch, "filter", c.filter, f, "SetChannelFilter")
		c.filter = f
		m.actualOutputs[ch].OutputFilter = f
		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) ChannelStopOrRelease(ch index.Channel) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		traceChannel(m, ch, "ChannelStopOrRelease")
		c.releasePlugin(&m.echoes)
		var n note.StopOrReleaseNote
		if c.target.Inst != nil && c.target.Inst.IsReleaseNote(n) {
			c.cv.Release()
			return nil
		}

		c.cv.Stop()
		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) ChannelStop(ch index.Channel) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		traceChannel(m, ch, "ChannelStop")
		c.releasePlugin(&m.echoes)
		m.actualOutputs[ch].CancelSampleEnd()
		if m.sampleMix != nil && !c.volumeGated && !c.cv.IsDone() {
			if source, ok := c.cv.(interface{ BeginCutRamp() bool }); ok && source.BeginCutRamp() {
				return nil
			}
		}

		c.cv.Stop()
		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) ChannelRelease(ch index.Channel) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		traceChannel(m, ch, "ChannelRelease")
		c.releasePlugin(&m.echoes)
		c.cv.Release()
		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) ChannelFadeout(ch index.Channel) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		traceChannel(m, ch, "ChannelFadeout")
		c.releasePlugin(&m.echoes)
		c.cv.Fadeout()
		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) GetNextChannelWavetableValue(ch index.Channel, speed int, depth float32, oscSelect Oscillator) (float32, error) {
	if int(oscSelect) >= NumOscillators {
		return 0, fmt.Errorf("oscillator select out of range: %v", oscSelect)
	}

	return withChannelReturningValue(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) (float32, error) {
		o := c.osc[oscSelect]
		if clock, ok := o.(interface{ NextWave(int, float32) float32 }); ok {
			return clock.NextWave(speed, depth), nil
		}

		var out float32
		policy, configured := c.memory.(interface{ FT2Waveforms() bool })
		ramp, supported := o.(interface {
			FT2Ramp(float32, oscillator.Oscillator) float32
		})
		if supported && configured && policy.FT2Waveforms() && o.GetWaveform()&3 == 1 {
			var vibrato oscillator.Oscillator
			if oscSelect == OscillatorTremolo {
				vibrato = c.osc[OscillatorVibrato]
			}
			out = ramp.FT2Ramp(depth, vibrato)
		} else {
			out = o.GetWave(depth)
		}

		o.Advance(speed)
		return out, nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) ApplyDelayCut(ch index.Channel, start, duration int) error {
	current, err := m.getChannel(ch)
	if err != nil {
		return err
	}

	tick := m.ticker.current.Tick
	cycle := m.tempo + m.extraTicks
	if current.noteAttack && start > 0 && start < cycle && m.repeats > 0 && tick%cycle == start {
		if err := m.SetChannelNoteAction(ch, note.ActionRetrigger, tick+cycle); err != nil {
			return err
		}
		current.target.Pos.Set(sampling.Pos{})
	}

	if tick == start+duration && !current.noteAttack {
		return m.ChannelStop(ch)
	}

	return nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelNoteAction(ch index.Channel, na note.Action, tick int) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		at := ActionTick{Action: na, Tick: tick}
		traceChannelOptionalValueChangeWithComment(m, ch, "target.ActionTick", c.target.ActionTick, at, "SetChannelNoteAction")
		c.target.ActionTick.Set(at)
		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) DoChannelRetrigger(ch index.Channel, volumeOp uint8, resetEnvelope bool) error {
	c, err := m.getChannel(ch)
	if err != nil {
		return err
	}

	restarting := c.cv.IsDone()
	if restarting {
		ended, ok := c.cv.(interface{ CanRestartSample() bool })
		if !ok || !ended.CanRestartSample() {
			return nil
		}

		if rule, ok := c.memory.(interface{ SuppressEndedRetrigger() bool }); ok && rule.SuppressEndedRetrigger() {
			return nil
		}

		m.actualOutputs[ch].BeginNote()
	}

	source, ok := c.cv.(voice.Sampler)
	if !ok {
		return nil
	}

	if (m.ticker.mode == LoopFT2 || m.ticker.mode == LoopST3 && restarting) && m.sampleMix != nil {
		if m.ticker.mode == LoopFT2 && m.canPastNote() && !c.cv.IsDone() {
			c.rampPastNote(m)
		}

		if ramp, ok := c.cv.(interface{ RestartSampleRamp() }); ok && !resetEnvelope {
			ramp.RestartSampleRamp()
		}
	}

	if resetEnvelope {
		c.cv.Attack()
	}

	if err := source.SetPos(sampling.Pos{}); err != nil {
		return err
	}

	switch volumeOp {
	case 6:
		return m.SlideChannelVolume(ch, 10.0/16, 0)
	case 7:
		return m.SlideChannelVolume(ch, .5, 0)
	case 14:
		return m.SlideChannelVolume(ch, 1.5, 0)
	case 15:
		return m.SlideChannelVolume(ch, 2, 0)
	case 1, 2, 3, 4, 5, 9, 10, 11, 12, 13:
		step := 1 << ((volumeOp & 7) - 1)
		if volumeOp < 8 {
			step = -step
		}

		return m.SlideChannelVolume(ch, 1, float32(step))
	}

	return nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetPatternLoopStart(ch index.Channel) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		state := m.loopState(ch)
		if m.ticker.mode == LoopFT2 {
			m.ticker.patternStart = m.ticker.current.Row
		}

		traceChannelValueChangeWithComment(m, ch, "patternLoopStart", state.start, m.ticker.current.Row, "SetPatternLoopStart")
		state.start = m.ticker.current.Row
		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetPatternLoops(ch index.Channel, count int) error {
	if count <= 0 {
		return fmt.Errorf("loop count out of range: %d", count)
	}

	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		state := m.loopState(ch)
		previous := state.remaining
		if previous == 0 {
			state.remaining = count
		} else {
			state.remaining--
		}

		traceChannelValueChangeWithComment(m, ch, "patternLoopCount", previous, state.remaining, "SetPatternLoops")
		if state.remaining != 0 {
			c.loopTarget.Set(state.start)
		} else if m.ticker.mode == LoopIT || m.ticker.mode == LoopST3 {
			state.start = m.ticker.current.Row + 1
		}

		return nil
	})

}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) hasInstrumentTuning(card, number int) bool {
	source, ok := m.instrumentSource(card).(interface{ HasTuning(int) bool })
	return ok && source.HasTuning(number)
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) hasChannelTuning(current *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) bool {
	if m.ticker.mode != LoopIT {
		return false
	}

	if action, pending := current.newNote.ActionTick.Get(); pending && action.Action == note.ActionRetrigger && m.hasInstrumentTuning(current.card, current.prev.InstrumentNumber) {
		return true
	}

	return m.hasInstrumentTuning(current.card, current.playing.instrument) && !current.cv.IsDone()
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) checkTunedPortamento(current *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
	if m.hasChannelTuning(current) {
		return errors.New("MPTM: tuned portamento is unsupported")
	}

	return nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) StartChannelPortaToNote(ch index.Channel) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if err := m.checkTunedPortamento(c); err != nil {
			return err
		}

		if (m.ticker.mode == LoopIT || m.ticker.mode == LoopST3 && m.sampleMix != nil) && c.newNote.Pos.IsSet() && c.cv.IsDone() {
			return nil
		}

		c.target.PortaActive = true
		if action, set := c.newNote.ActionTick.Get(); set && m.ticker.mode == LoopIT && action.Action != note.ActionRetrigger {
			return nil
		}

		if incoming, set := c.newNote.Inst.Get(); set && c.target.Inst != nil {
			switch m.ticker.mode {
			case LoopIT:
				if incoming != nil && c.newNote.Pos.IsSet() && incoming != c.target.Inst {
					profile, ok := c.memory.(interface{ ITPortaSettings() (bool, bool, bool) })
					if !ok {
						return nil
					}

					compatible, restart, _ := profile.ITPortaSettings()
					if current, ok := c.cv.(interface {
						ChangePortaInstrument(*instrument.Instrument[TPeriod, TMixingVolume, TVolume, TPanning]) bool
					}); ok && !compatible && current.ChangePortaInstrument(incoming) {
						c.playing.instrument = incoming.InstrumentNumber()
						break
					}

					if compatible {
						c.newNote.Inst.Set(c.target.Inst)
						_, key := m.instrumentSource(c.card).GetInstrument(c.prev.InstrumentNumber, c.prev.Semitone)
						c.newNote.Period.Set(m.periodAtRate(note.Normal(key), c.target.Inst.SampleRate))
					} else {
						if ramp := mixing.VoiceRamp(c.cv); ramp != nil && m.actualOutputs[ch].TailFrames() == 0 {
							m.transferOffset(int(ch), ramp.LastFrame())
						}

						c.target.TriggerNNA = false
						if restart {
							return nil
						}

						c.target.PortaPeriod, _ = c.newNote.Period.Get()
						c.newNote.Period.Reset()
						c.newNote.Pos.Set(sampling.Pos{})
						if pan, ok := c.cv.(voice.PanModulator[TPanning]); ok {
							return pan.SetPanDelta(0)
						}

						return nil
					}
				}

			case LoopFT2:
				c.prev.InstrumentNumber = c.newNote.priorInstrument
				c.newNote.Inst.Set(c.target.Inst)
				if c.newNote.NewNoteAction.IsSet() {
					explicit := c.newNote.Vol
					c.newNote.Pan.Reset()
					if err := c.decodeInstrument(m, &c.newNote, c.target.Inst); err != nil {
						return err
					}

					if c.newNote.explicitVolume {
						c.newNote.Vol = explicit
					}
				}

			case LoopMOD:
				c.newNote.Inst.Reset()
				if profile, ok := c.memory.(interface{ IsProTracker() bool }); ok && profile.IsProTracker() && incoming != nil {
					if err := m.SetChannelSampleRate(ch, incoming.SampleRate); err != nil {
						return err
					}
				}
			}
		}

		if action, set := c.newNote.ActionTick.Get(); set && action.Action == note.ActionRetrigger && m.ticker.mode == LoopIT {
			if c.target.Inst != nil && c.target.Inst.Static.LegacyPitchPan {
				if pitchPan, ok := c.cv.(voice.PitchPanModulator[TPanning]); ok && pitchPan.IsPitchPanEnabled() {
					if err := pitchPan.SetPitchPanNote(c.prev.Semitone); err != nil {
						return err
					}
				}
			}

			if pan, ok := c.cv.(voice.PanModulator[TPanning]); ok {
				if err := pan.SetPanDelta(0); err != nil {
					return err
				}
			}
		}

		traceChannelOptionalValueResetWithComment(m, ch, "newNote.ActionTick", c.newNote.ActionTick, "StartChannelPortaToNote")
		c.newNote.ActionTick.Reset()

		if p, set := c.newNote.Period.Get(); set && c.newNote.Pos.IsSet() {
			if tuned, ok := m.ms.PeriodConverter.(finetuneConverter[TPeriod]); ok && c.target.Inst != nil {
				key := int(c.prev.Semitone) + int(c.target.Inst.Static.RelativeNoteNumber)
				p = tuned.GetPeriodWithFinetune(key, c.target.Finetune)
			}

			traceChannelOptionalValueResetWithComment(m, ch, "newNote.Period", c.newNote.Period, "StartChannelPortaToNote")
			c.newNote.Period.Reset()
			traceChannelStateChange(m, ch, "target.PortaPeriod", c.target.PortaPeriod, p, "StartChannelPortaToNote")
			c.target.PortaPeriod = p
			c.target.PortaReachedFromBelow = false
			if source, ok := c.cv.(interface{ AlignPortaLoop() }); ok {
				source.AlignPortaLoop()
			}

			if profile, ok := c.memory.(interface{ DeferOPLPortamento() bool }); ok && profile.DeferOPLPortamento() && c.target.Inst != nil {
				_, c.target.OPLPortaPending = c.target.Inst.Inst.(*instrument.OPL2)
			}
		}

		traceChannelOptionalValueResetWithComment(m, ch, "newNote.Pos", c.newNote.Pos, "StartChannelPortaToNote")
		c.newNote.Pos.Reset()
		c.target.TriggerNNA = false

		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) DoChannelPortaToNote(ch index.Channel, delta period.Delta) error {
	return m.slideToDestination(ch, delta, false)
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) ITZeroSpeedPorta(ch index.Channel) error {
	return m.slideToDestination(ch, 0, true)
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) slideToDestination(ch index.Channel, delta period.Delta, combined bool) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if err := m.checkTunedPortamento(c); err != nil {
			return err
		}

		if c.target.OPLPortaPending || c.target.PortaPeriod.IsInvalid() {
			return nil
		}

		if freqMod, ok := c.cv.(voice.FreqModulator[TPeriod]); ok {
			var p TPeriod
			if m.ms.Quirks.PortaToNoteUsesModifiedPeriod {
				var err error
				p, err = freqMod.GetFinalPeriod()
				if err != nil {
					return err
				}
			} else {
				p = freqMod.GetPeriod()
			}

			if p.IsInvalid() {
				return nil
			}

			tp, err := slidePorta(m.ms.PeriodConverter, m.ticker.mode, p, &c.target.PortaPeriod, &c.target.PortaReachedFromBelow, delta, combined)
			if err != nil {
				return err
			}

			traceChannelStateChange(m, ch, "target.Period", p, tp, "DoChannelPortaToNote (%d)", delta)
			return freqMod.SetPeriod(tp)
		}

		return nil
	})
}

type zeroSpeedPorta[Pitch period.Period] interface {
	ITZeroSpeedPorta(target Pitch) Pitch
}

func slidePorta[Pitch period.Period](pc period.PeriodConverter[Pitch], mode PatternLoopMode, current Pitch, target *Pitch, fromBelow *bool, delta period.Delta, combined bool) (Pitch, error) {
	if targetPitch := *target; targetPitch.IsInvalid() || current.IsInvalid() {
		return current, nil
	}

	below := pc.GetFrequency(current) < pc.GetFrequency(*target)
	next, err := pc.PortaToNote(current, delta, *target)
	if err != nil {
		return current, err
	}

	if mode == LoopIT && combined && delta == 0 {
		if pitch, ok := any(current).(zeroSpeedPorta[Pitch]); ok {
			next = pitch.ITZeroSpeedPorta(*target)
		}
	} else if mode == LoopFT2 && *fromBelow && below {
		next = *target
	}

	if any(next) == any(*target) {
		switch mode {
		case LoopIT, LoopMOD:
			var empty Pitch
			*target = empty
		case LoopFT2:
			*fromBelow = *fromBelow || below
		}
	}

	return next, nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) DoChannelPortaDown(ch index.Channel, delta period.Delta) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if err := m.checkTunedPortamento(c); err != nil {
			return err
		}

		if freqMod, ok := c.cv.(voice.FreqModulator[TPeriod]); ok {
			p := freqMod.GetPeriod()
			tp, err := m.ms.PeriodConverter.PortaDown(p, delta)
			if err != nil {
				return err
			}

			traceChannelStateChange(m, ch, "target.Period", p, tp, "DoChannelPortaDown (%d)", delta)
			return freqMod.SetPeriod(tp)
		}

		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) DoChannelPortaUp(ch index.Channel, delta period.Delta) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if err := m.checkTunedPortamento(c); err != nil {
			return err
		}

		if freqMod, ok := c.cv.(voice.FreqModulator[TPeriod]); ok {
			p := freqMod.GetPeriod()
			tp, err := m.ms.PeriodConverter.PortaUp(p, delta)
			if err != nil {
				return err
			}

			traceChannelStateChange(m, ch, "target.Period", p, tp, "DoChannelPortaUp (%d)", delta)
			if m.ticker.mode == LoopST3 && m.sampleMix != nil && !p.IsInvalid() && tp.IsInvalid() {
				return m.ChannelStop(ch)
			}

			if m.ticker.mode == LoopIT && !p.IsInvalid() && tp.IsInvalid() {
				c.cv.Stop()
				return nil
			}

			return freqMod.SetPeriod(tp)
		}

		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) ArpeggioIndex(ch index.Channel, tick int) int {
	memory, err := m.GetChannelMemory(ch)
	ft2, ok := memory.(interface{ FT2Arpeggio() bool })
	if err != nil || !ok || !ft2.FT2Arpeggio() || m.tempo <= 0 {
		return tick % 3
	}

	if tick == 0 {
		return 0
	}

	position := m.tempo - tick%m.tempo
	if position > 16 {
		return 2
	}

	if position == 16 {
		return 0
	}

	return position % 3
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) DoChannelArpeggio(ch index.Channel, delta int8) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if freqMod, ok := c.cv.(voice.FreqModulator[TPeriod]); ok {
			p := freqMod.GetPeriod()

			if !c.target.ArpeggioBase.IsSet() {
				c.target.ArpeggioBase.Set(p)
			}

			tp, _ := c.target.ArpeggioBase.Get()
			ratio := 1.0
			if (delta != 0 || m.ticker.mode == LoopST3 && m.sampleMix != nil) && !tp.IsInvalid() {
				ft2, xm := c.memory.(interface{ FT2Arpeggio() bool })
				tuned, nativeXM := m.ms.PeriodConverter.(interface {
					finetuneConverter[TPeriod]
					Arpeggio(TPeriod, int8, note.Finetune) TPeriod
				})
				switch {
				case m.ticker.mode == LoopIT && c.target.Inst != nil:
					if source, ok := m.instrumentSource(c.card).(interface {
						TunedArpeggio(int, note.Semitone, int8, TPeriod) (TPeriod, bool, error)
					}); ok {
						pitch, found, err := source.TunedArpeggio(c.playing.instrument, c.playing.key, delta, tp)
						if err != nil {
							return err
						}

						if found {
							tp = pitch
							break
						}
					}

					tp, ratio = m.arpeggios.it(m.ms.PeriodConverter, tp, delta, c.cv.GetSampleRate())
				case nativeXM && xm && c.target.Inst != nil:
					if ft2.FT2Arpeggio() {
						tp = tuned.Arpeggio(tp, delta, c.target.Finetune)
					} else {
						key := int(c.prev.Semitone) + int(c.target.Inst.Static.RelativeNoteNumber) + int(delta)
						tp = tuned.GetPeriodWithFinetune(key, c.target.Finetune)
					}

				case xm && ft2.FT2Arpeggio() && c.target.Inst != nil:
					tp, ratio = xmArpeggioPitch(m.arpeggios, m.ms.PeriodConverter, tp, delta, int(c.target.Inst.Static.RelativeNoteNumber), c.cv.GetSampleRate())
				case m.ticker.mode == LoopMOD:
					mode, ok := c.memory.(interface{ IsProTracker() bool })
					if tuned, native := m.ms.PeriodConverter.(interface {
						MODArpeggio(TPeriod, int8, frequency.Frequency, bool) TPeriod
					}); native && c.target.Inst != nil {
						tp = tuned.MODArpeggio(tp, delta, c.cv.GetSampleRate(), ok && mode.IsProTracker())
					} else {
						tp, ratio = m.arpeggios.mod(m.ms.PeriodConverter, tp, delta, ok && mode.IsProTracker())
					}

				case m.ticker.mode == LoopST3 && c.target.Inst != nil:
					tp = m.periodAtRate(note.Normal(int(c.prev.Semitone)+int(delta)), c.cv.GetSampleRate())
				default:
					tp = m.ConvertToPeriod(note.Normal(int(c.prev.Semitone) + int(delta)))
				}
			}

			if tuned, ok := c.cv.(interface{ SetArpeggioRatio(float64) }); ok {
				tuned.SetArpeggioRatio(ratio)
			}

			traceChannelStateChange(m, ch, "target.Period", p, tp, "DoChannelArpeggio")
			return freqMod.SetPeriod(tp)
		}

		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SlideChannelVolume(ch index.Channel, multiplier, add float32) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if ampMod, ok := c.cv.(voice.AmpModulator[TGlobalVolume, TMixingVolume, TVolume]); ok {
			vol := ampMod.GetVolume()
			v, err := slideValue(vol, multiplier, add, "channel volume")
			if err != nil {
				return err
			}

			traceChannelValueChangeWithComment[TVolume](m, ch, "vol", vol, v, "SlideChannelVolume")
			return ampMod.SetVolume(v)
		}

		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SlideChannelMixingVolume(ch index.Channel, multiplier, add float32) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if ampMod, ok := c.cv.(voice.AmpModulator[TGlobalVolume, TMixingVolume, TVolume]); ok {
			mv := ampMod.GetMixingVolume()
			v, err := slideValue(mv, multiplier, add, "channel mixing volume")
			if err != nil {
				return err
			}

			traceChannelValueChangeWithComment[TMixingVolume](m, ch, "mv", mv, v, "SlideChannelMixingVolume")
			return ampMod.SetMixingVolume(v)
		}

		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelHighOffset(ch index.Channel, offset int) error {
	current, err := m.getChannel(ch)
	if err != nil {
		return err
	}

	inst, set := current.newNote.Inst.Get()
	if !set {
		inst = current.target.Inst
	}

	if inst != nil {
		if sample, ok := inst.GetData().(*instrument.PCM[TMixingVolume, TVolume, TPanning]); ok {
			if _, end, _ := sample.PlaybackBounds(); offset < end {
				return m.SetChannelPos(ch, sampling.Pos{Pos: offset})
			}
		}
	}

	return nil
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelReverse(ch index.Channel, reverse, hasNote bool) error {
	current, err := m.getChannel(ch)
	if err != nil || current.target.Inst == nil {
		return err
	}

	source, ok := current.cv.(voice.Sampler)
	if !ok {
		return nil
	}

	sample, ok := current.target.Inst.GetData().(*instrument.PCM[TMixingVolume, TVolume, TPanning])
	if !ok {
		return nil
	}

	pos, err := source.GetPos()
	if err != nil {
		return err
	}

	_, end, looping := sample.PlaybackBounds()
	startAtEnd := hasNote || !looping
	if m.ticker.mode == LoopIT {
		startAtEnd = current.noteAttack
	}

	if reverse && pos.Pos == 0 && pos.Phase() == 0 && end > 0 && startAtEnd {
		pos.Pos = end - 1
		if m.ticker.mode != LoopIT {
			pos.SetPhase(^uint32(0))
		}
	}

	pos.SetReverse(reverse)
	return source.SetPos(pos)
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelPos(ch index.Channel, pos sampling.Pos) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		inst, set := c.newNote.Inst.Get()
		if !set {
			inst = c.target.Inst
		}

		if inst != nil && pos.Pos > 0 {
			if sample, ok := inst.GetData().(*instrument.PCM[TMixingVolume, TVolume, TPanning]); ok {
				begin, end, looping := sample.PlaybackBounds()
				if pos.Pos >= end {
					switch m.ticker.mode {
					case LoopIT:
						if rule, ok := c.memory.(interface{ ClipOffsetAtEnd() bool }); ok && rule.ClipOffsetAtEnd() {
							pos.Pos = end
						} else {
							pos.Pos = 0
						}

					case LoopFT2:
						c.newNote.Inst.Reset()
						c.newNote.Pos.Reset()
						c.newNote.ActionTick.Set(ActionTick{Action: note.ActionCut})
						return nil
					case LoopST3:
						if looping {
							pos.Pos = begin + (pos.Pos-begin)%(end-begin)
						} else {
							pos.Pos = end
						}

					case LoopMOD:
						if looping {
							pos.Pos = begin
						}
					}
				}
			}
		}

		traceChannelOptionalValueChangeWithComment(m, ch, "newNote.Pos", c.newNote.Pos, pos, "SetChannelPos")
		c.newNote.Pos.Set(pos)
		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelEnvelopePositions(ch index.Channel, pos int) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if volEnv, ok := c.cv.(voice.VolumeEnvelope[TGlobalVolume, TMixingVolume, TVolume]); ok {
			volPos := volEnv.GetVolumeEnvelopePosition()
			traceChannelValueChangeWithComment(m, ch, "volEnv.Pos", volPos, pos, "SetChannelEnvelopePositions")
			if err := volEnv.SetVolumeEnvelopePosition(pos); err != nil {
				return err
			}
		}

		if pitchEnv, ok := c.cv.(voice.PitchEnvelope[TPeriod]); ok {
			pitchPos := pitchEnv.GetPitchEnvelopePosition()
			traceChannelValueChangeWithComment(m, ch, "pitchEnv.Pos", pitchPos, pos, "SetChannelEnvelopePositions")
			if err := pitchEnv.SetPitchEnvelopePosition(pos); err != nil {
				return err
			}
		}

		if panEnv, ok := c.cv.(voice.PanEnvelope[TPanning]); ok {
			if policy, ok := c.cv.(interface{ CanSetPanEnvelopePosition() bool }); ok && !policy.CanSetPanEnvelopePosition() {
				return nil
			}

			panPos := panEnv.GetPanEnvelopePosition()
			traceChannelValueChangeWithComment(m, ch, "panEnv.Pos", panPos, pos, "SetChannelEnvelopePositions")
			if err := panEnv.SetPanEnvelopePosition(pos); err != nil {
				return err
			}
		}

		if filterEnv, ok := c.cv.(voice.FilterEnvelope); ok {
			filtPos := filterEnv.GetFilterEnvelopePosition()
			traceChannelValueChangeWithComment(m, ch, "filterEnv.Pos", filtPos, pos, "SetChannelEnvelopePositions")
			return filterEnv.SetFilterEnvelopePosition(pos)
		}

		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SlideChannelPan(ch index.Channel, multiplier, add float32) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if panMod, ok := c.cv.(voice.PanModulator[TPanning]); ok {
			p := panMod.GetPan()
			v, err := slideValue(p, multiplier, add, "channel panning")
			if err != nil {
				return err
			}

			traceChannelValueChangeWithComment[TPanning](m, ch, "pan", p, v, "SlideChannelPan")
			return panMod.SetPan(v)
		}

		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelVolumeActive(ch index.Channel, on bool) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		traceChannelValueChangeWithComment(m, ch, "active", !c.volumeGated, on, "SetChannelVolumeActive")
		c.volumeGated = !on
		if hardware, ok := c.cv.(interface{ SetOPL2VolumeGated(bool) }); ok {
			hardware.SetOPL2VolumeGated(c.volumeGated)
		}

		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelOscillatorWaveform(ch index.Channel, osc Oscillator, wave oscillator.WaveTableSelect) error {
	if int(osc) >= NumOscillators {
		return fmt.Errorf("oscillator select out of range: %v", osc)
	}

	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		wf := c.osc[osc].GetWaveform()
		traceChannelValueChangeWithComment(m, ch, fmt.Sprintf("osc[%d].wave", osc), wf, wave, "SetChannelOscillatorWaveform")
		c.osc[osc].SetWaveform(wave)
		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) DoChannelPastNoteEffect(ch index.Channel, na note.Action) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		c.doPastNoteAction(m, na)
		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelNewNoteAction(ch index.Channel, na note.Action) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		traceChannelValueChangeWithComment(m, ch, "nna", c.nna, na, "SetChannelNewNoteAction")
		c.nna = na
		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelVolumeEnvelopeEnable(ch index.Channel, enabled bool) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if volEnv, ok := c.cv.(voice.VolumeEnvelope[TGlobalVolume, TMixingVolume, TVolume]); ok {
			on := volEnv.IsVolumeEnvelopeEnabled()
			traceChannelValueChangeWithComment(m, ch, "volEnv.enabled", on, enabled, "SetChannelVolumeEnvelopeEnable")
			return volEnv.EnableVolumeEnvelope(enabled)
		}

		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelPanningEnvelopeEnable(ch index.Channel, enabled bool) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if panEnv, ok := c.cv.(voice.PanEnvelope[TPanning]); ok {
			on := panEnv.IsPanEnvelopeEnabled()
			traceChannelValueChangeWithComment(m, ch, "panEnv.enabled", on, enabled, "SetChannelPanningEnvelopeEnable")
			return panEnv.EnablePanEnvelope(enabled)
		}

		return nil
	})
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) SetChannelPitchEnvelopeEnable(ch index.Channel, enabled bool) error {
	return withChannel(m, ch, func(c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) error {
		if enabled && m.hasChannelTuning(c) && c.target.Inst != nil {
			if pcm, ok := c.target.Inst.Inst.(*instrument.PCM[TMixingVolume, TVolume, TPanning]); ok && !pcm.PitchFiltMode && len(pcm.PitchFiltEnv.Values) != 0 {
				return errors.New("MPTM: tuned pitch envelope is unsupported")
			}
		}

		if pitchEnv, ok := c.cv.(voice.PitchEnvelope[TPeriod]); ok {
			on := pitchEnv.IsPitchEnvelopeEnabled()
			traceChannelValueChangeWithComment(m, ch, "pitchEnv.enabled", on, enabled, "SetChannelPitchEnvelopeEnable")
			return pitchEnv.EnablePitchEnvelope(enabled)
		}

		return nil
	})
}
