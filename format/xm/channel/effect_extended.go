package channel

import (
	"fmt"

	xmPanning "github.com/gotracker/playback/format/xm/panning"
	xmVolume "github.com/gotracker/playback/format/xm/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
)

type ExtendedCommand[Pitch period.Period] struct {
	Param   DataEffect
	HasNote bool
}

func (effect ExtendedCommand[Pitch]) String() string    { return fmt.Sprintf("X%02x", byte(effect.Param)) }
func (effect ExtendedCommand[Pitch]) TraceData() string { return effect.String() }

func (effect ExtendedCommand[Pitch]) RowStart(ch index.Channel, player machine.Machine[Pitch, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning]) error {
	param := effect.Param & 15
	switch effect.Param >> 4 {
	case 6:
		return player.AddExtraTicks(int(param))
	case 7:
		switch param {
		case 0, 1, 2:
			return player.DoChannelPastNoteEffect(ch, [...]note.Action{note.ActionCut, note.ActionRelease, note.ActionFadeout}[param])
		case 3, 4, 5, 6:
			return player.SetChannelNewNoteAction(ch, [...]note.Action{note.ActionCut, note.ActionContinue, note.ActionRelease, note.ActionFadeout}[param-3])
		case 7, 8:
			return player.SetChannelVolumeEnvelopeEnable(ch, param == 8)
		case 9, 10:
			return player.SetChannelPanningEnvelopeEnable(ch, param == 10)
		case 11, 12:
			return player.SetChannelPitchEnvelopeEnable(ch, param == 12)
		}

	case 9:
		switch param {
		case 0, 1:
			if param == 1 {
				if err := player.SetChannelPan(ch, xmPanning.DefaultPanning); err != nil {
					return err
				}
			}

			return player.SetChannelSurround(ch, param == 1)
		case 10, 11:
			if control, ok := player.(interface{ SetSurroundPan(bool) }); ok {
				control.SetSurroundPan(param == 11)
			}

		case 12, 13:
			if control, ok := player.(interface{ SetLocalFilters(bool) }); ok {
				control.SetLocalFilters(param == 13)
			}
		}

	case 10:
		mem, err := machine.GetChannelMemory[*Memory](player, ch)
		if err != nil {
			return err
		}

		mem.highOffset = int(param) << 16
		if effect.HasNote {
			if control, ok := player.(interface {
				SetChannelHighOffset(index.Channel, int) error
			}); ok {
				return control.SetChannelHighOffset(ch, mem.highOffset)
			}
		}
	}

	return nil
}

func (effect ExtendedCommand[Pitch]) Tick(ch index.Channel, player machine.Machine[Pitch, xmVolume.XmVolume, xmVolume.XmVolume, xmVolume.XmVolume, xmPanning.Panning], tick int) error {
	if tick == 0 && (effect.Param == 0x9e || effect.Param == 0x9f) {
		if control, ok := player.(interface {
			SetChannelReverse(index.Channel, bool, bool) error
		}); ok {
			return control.SetChannelReverse(ch, effect.Param == 0x9f, effect.HasNote)
		}
	}

	return nil
}
