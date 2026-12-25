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
		ParameterStart        float32
		Inst                  *instrument.Instrument[TPeriod, TMixingVolume, TVolume, TPanning]
		Pos                   optional.Value[sampling.Pos]
		ActionTick            optional.Value[ActionTick]
		TriggerNNA            bool
	}
	newNote NewNoteInfo[TPeriod, TMixingVolume, TVolume, TPanning]

	glissando    bool
	card         int
	surround     bool
	volumeGated  bool
	filter       filter.Filter
	pluginSlot   uint32
	pluginOff    [3]byte
	pluginTuning int
	reverb       bool
	noteAttack   bool
	nna          note.Action
	playing      noteIdentity

	cv        voice.RenderVoice[TPeriod, TGlobalVolume, TMixingVolume, TVolume, TPanning]
	pastNotes pastNoteList

	instructions []instruction.Instruction
}
