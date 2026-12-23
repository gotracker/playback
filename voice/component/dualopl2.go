package component

import (
	"github.com/gotracker/opl2"
	"github.com/gotracker/playback/mixing/volume"
)

type DualOPL2 struct {
	Left, Right *opl2.Chip
	slots       [2]OPL2Slots
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) BindDualOPL2(pair *DualOPL2) {
	if pair == nil || o.dual != nil && o.dual[0].slots == &pair.slots[0] {
		return
	}

	o.chip, o.slots, o.opl3, o.rhythm = nil, nil, nil, nil
	o.channel = -1
	if o.dual == nil {
		o.dual = new([2]OPL2[TPeriod, TMixingVolume, TVolume])
	}

	for side, chip := range [2]*opl2.Chip{pair.Left, pair.Right} {
		voice := &o.dual[side]
		voice.Setup(chip, o.preferred, o.reg, o.periodConverter, o.baseFreq, o.defaultVolume)
		voice.slots = &pair.slots[side]
	}
}

func (o *OPL2[TPeriod, TMixingVolume, TVolume]) advanceDual(gain volume.Volume, pitch TPeriod) {
	for side := range o.dual {
		voice := &o.dual[side]
		if o.stereo&(0x10<<side) == 0 {
			if voice.channel >= 0 {
				voice.Cut()
			}

			continue
		}

		if o.keyOn && !voice.keyOn {
			voice.DeferredAttack()
		}

		voice.Advance(gain, pitch)
	}
}
