package machine

import (
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/song"
)

type instrumentKeyboard interface {
	IsUnmappedKey(int, note.Semitone) bool
}

type finetuneConverter[Pitch Period] interface {
	GetPeriodWithFinetune(int, note.Finetune) Pitch
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) instrumentSource(card int) song.Data {
	if m.rack != nil {
		if source := m.rack.cards[card].audio.InstrumentSource; source != nil {
			return source
		}
	}

	return m.songData
}

func (m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) periodAtRate(n note.Note, rate frequency.Frequency) TPeriod {
	if tuned, ok := m.ms.PeriodConverter.(interface {
		GetPeriodAtRate(note.Note, frequency.Frequency) TPeriod
	}); ok {
		return tuned.GetPeriodAtRate(n, rate)
	}

	return m.ConvertToPeriod(n)
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) decodeNote(m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning], d song.ChannelData[TVolume]) (bool, error) {
	var changeNote NewNoteInfo[TPeriod, TMixingVolume, TVolume, TPanning]
	changeNote.priorInstrument = c.prev.InstrumentNumber

	hasNote, hasInstrument := d.HasNote(), d.HasInstrument()
	if row, ok := d.(interface{ IgnoreNoteAndInstrument() bool }); ok && row.IgnoreNoteAndInstrument() {
		hasNote, hasInstrument = false, false
	}

	var n note.Note
	if hasNote {
		if dn := d.GetNote(); dn.Type() != note.SpecialTypeEmpty {
			n = dn
		}
	}

	var (
		st                     note.Semitone
		na                     note.Action = note.ActionContinue
		needNoteInstIdent      bool
		wantInstrumentDefaults bool
		wantTriggerNNA         bool
	)
	if n != nil {
		switch n.Type() {
		case note.SpecialTypeNormal:
			st = note.Semitone(n.(note.Normal))
			na = note.ActionRetrigger

		case note.SpecialTypeStop:
			na = note.ActionCut

		case note.SpecialTypeRelease:
			na = note.ActionRelease

		case note.SpecialTypeFadeout:
			na = note.ActionFadeout

		case note.SpecialTypeStopOrRelease:
			// assume cut
			na = note.ActionCut
			needNoteInstIdent = true
		}
	}

	_, normal := n.(note.Normal)
	start := 0
	if offsets, ok := c.memory.(interface{ NoteStartOffset(bool, bool) int }); ok {
		start = offsets.NoteStartOffset(hasInstrument, normal)
	}

	if normal {
		c.prev.Semitone = st
	} else if last, set := c.prev.Arpeggio.Get(); set && n == nil {
		if slide, ok := d.(interface{ ContinuesArpeggio(song.ChannelMemory) bool }); ok && slide.ContinuesArpeggio(c.memory) {
			changeNote.Period.Set(last)
		}
	}

	if hasInstrument {
		c.prev.InstrumentNumber = d.GetInstrument()
		if reset, ok := c.memory.(interface{ ResetInstrumentTremor() }); ok && c.prev.InstrumentNumber != 0 {
			reset.ResetInstrumentTremor()
			c.volumeGated = false
		}
	}

	var inst *instrument.Instrument[TPeriod, TMixingVolume, TVolume, TPanning]
	if hasInstrument || normal && c.prev.InstrumentNumber != 0 {
		number := c.prev.InstrumentNumber
		source := m.instrumentSource(c.card)
		if keyboard, ok := source.(instrumentKeyboard); ok && (normal || n == nil) && keyboard.IsUnmappedKey(number, c.prev.Semitone) {
			return false, nil
		}

		var ii instrument.InstrumentIntf
		ii, st = source.GetInstrument(number, c.prev.Semitone)
		inst, _ = ii.(*instrument.Instrument[TPeriod, TMixingVolume, TVolume, TPanning])
		pendingMODSample := m.ticker.mode == LoopMOD && n == nil
		if hasInstrument && !pendingMODSample {
			changeNote.Period.Set(c.prev.Period)
		}

		if pendingMODSample && inst != nil {
			profile, ok := c.memory.(interface{ IsProTracker() bool })
			if swapper, supported := c.cv.(interface {
				QueueMODSample(*instrument.Instrument[TPeriod, TMixingVolume, TVolume, TPanning])
			}); ok && profile.IsProTracker() && supported {
				swapper.QueueMODSample(inst)
			}
		}

		pendingXMInstrument := m.ticker.mode == LoopFT2 && n == nil && inst != nil && c.target.Inst == nil
		if !pendingMODSample && !pendingXMInstrument && (hasInstrument || inst != nil && inst != c.target.Inst) {
			changeNote.Inst.Set(inst)
		}

		wantInstrumentDefaults = inst != nil && (hasInstrument || m.ticker.mode == LoopFT2 && c.target.Inst == nil)
		wantTriggerNNA = true
		if n == nil && wantInstrumentDefaults && c.target.Inst != nil && m.ticker.mode == LoopIT {
			if profile, ok := c.memory.(interface{ ITPortaSettings() (bool, bool, bool) }); ok {
				_, _, legacy := profile.ITPortaSettings()
				if !legacy && number == changeNote.priorInstrument && !c.cv.IsDone() {
					changeNote.Inst.Reset()
				} else if inst != c.target.Inst || c.cv.IsDone() {
					na = note.ActionRetrigger
					changeNote.Period.Set(m.periodAtRate(note.Normal(st), inst.SampleRate))
				}
			}
		}
	}

	if needNoteInstIdent && !hasInstrument {
		inst = c.target.Inst
	}

	if inst != nil && n != nil {
		if needNoteInstIdent {
			if inst.IsReleaseNote(n) {
				na = note.ActionRelease
			} else if inst.IsStopNote(n) {
				na = note.ActionCut
			}
		}
	}

	if normal {
		if tuned, ok := m.ms.PeriodConverter.(finetuneConverter[TPeriod]); ok && inst != nil {
			pitch := tuned.GetPeriodWithFinetune(int(st)+int(inst.Static.RelativeNoteNumber), inst.GetFinetune())
			if pitch.IsInvalid() {
				return false, nil
			}

			changeNote.Period.Set(pitch)
		} else {
			var rate frequency.Frequency
			if inst != nil {
				rate = inst.SampleRate
			}

			pitch := m.periodAtRate(note.Normal(st), rate)
			if m.us.RawMODPeriods && m.ticker.mode == LoopMOD {
				if source, ok := d.(interface{ OriginalPeriod() TPeriod }); ok {
					if raw := source.OriginalPeriod(); !raw.IsInvalid() {
						pitch = raw
					}
				}
			}

			if !pitch.IsInvalid() {
				changeNote.Period.Set(pitch)
			}
		}
	}

	if m.ticker.mode == LoopIT && inst != nil && (normal || na == note.ActionRetrigger) {
		if source, ok := m.instrumentSource(c.card).(interface {
			TunedPeriod(int, note.Semitone) (TPeriod, bool)
		}); ok {
			if pitch, found := source.TunedPeriod(c.prev.InstrumentNumber, c.prev.Semitone); found {
				changeNote.Period.Set(pitch)
			}
		}
	}

	if na != note.ActionContinue {
		changeNote.ActionTick.Set(ActionTick{Action: na, Tick: 0})
		if na == note.ActionRetrigger {
			if start > 0 && inst != nil {
				if sample, ok := inst.GetData().(*instrument.PCM[TMixingVolume, TVolume, TPanning]); ok {
					_, end, _ := sample.PlaybackBounds()
					start = min(start, max(0, end-1))
				}
			}

			changeNote.Pos.Set(sampling.Pos{Pos: start})
		}
	}

	if wantInstrumentDefaults {
		if err := c.decodeInstrument(m, &changeNote, inst); err != nil {
			return false, err
		}
	}

	if level, ok := song.ExplicitChannelVolume(d); ok {
		changeNote.Vol.Set(level)
		changeNote.explicitVolume = true
	}

	c.newNote = changeNote
	c.target.TriggerNNA = wantTriggerNNA
	return true, nil
}

func (c *channel[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]) decodeInstrument(m *machine[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning], changeNote *NewNoteInfo[TPeriod, TMixingVolume, TVolume, TPanning], inst *instrument.Instrument[TPeriod, TMixingVolume, TVolume, TPanning]) error {
	if inst == nil {
		return nil
	}

	changeNote.Vol.Set(inst.GetDefaultVolume())
	changeNote.NewNoteAction.Set(inst.GetNewNoteAction())

	switch d := inst.GetData().(type) {
	case *instrument.PCM[TMixingVolume, TVolume, TPanning]:
		if pan, set := d.Panning.Get(); set {
			changeNote.Pan.Set(pan)
		} else if m.ticker.mode == LoopIT {
			changeNote.Pan = inst.Static.Panning
		}

	case *instrument.OPL2:
		// TODO - is there anything to actually do here?
	}
	return nil
}
