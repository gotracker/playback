package machine

import (
	"github.com/heucuva/optional"

	"github.com/gotracker/playback/filter"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/player/machine/instruction"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice"
	"github.com/gotracker/playback/voice/oscillator"
)

type channel[TPeriod Period, TGlobalVolume, TMixingVolume, TVolume Volume, TPanning Panning] struct {
	enabled     bool
	memory      song.ChannelMemory
	osc         [NumOscillators]oscillator.Oscillator
	patternLoop patternLoop
	loopTarget  optional.Value[index.Row]

	prev struct {
		Period           TPeriod
		Arpeggio         optional.Value[TPeriod]
		Inst             *instrument.Instrument[TPeriod, TMixingVolume, TVolume, TPanning]
		Semitone         note.Semitone
		InstrumentNumber int
	}
	target struct {
		Finetune              note.Finetune
		PortaPeriod           TPeriod
		PortaBase             optional.Value[TPeriod]
		PortaActive           bool
		PortaReachedFromBelow bool
		OPLPortaPending       bool
		ArpeggioBase          optional.Value[TPeriod]
		Inst                  *instrument.Instrument[TPeriod, TMixingVolume, TVolume, TPanning]
		Pos                   optional.Value[sampling.Pos]
		ActionTick            optional.Value[ActionTick]
		TriggerNNA            bool
	}
	newNote NewNoteInfo[TPeriod, TMixingVolume, TVolume, TPanning]

	glissando     bool
	surround      bool
	volumeGated   bool
	filter        filter.Filter
	pluginSlot    uint32
	filterEnabled bool
	nna           note.Action
	playing       noteIdentity

	cv        voice.RenderVoice[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]
	pastNotes pastNoteList

	instructions []instruction.Instruction
}

type channelInfo[TPeriod Period, TMixingVolume, TVolume Volume, TPanning Panning] struct {
	Period TPeriod
	Inst   *instrument.Instrument[TPeriod, TMixingVolume, TVolume, TPanning]
}

type channelTargets[TPeriod Period, TMixingVolume, TVolume Volume, TPanning Panning] struct {
	channelInfo[TPeriod, TMixingVolume, TVolume, TPanning]

	Pos        optional.Value[sampling.Pos]
	Action     note.Action
	ActionTick int
}
