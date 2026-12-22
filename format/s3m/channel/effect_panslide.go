package channel

import (
	"fmt"

	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/voice/types"
)

type PanSlide DataEffect

func (e PanSlide) String() string    { return fmt.Sprintf("P%02x", byte(e)) }
func (e PanSlide) TraceData() string { return e.String() }

func (e PanSlide) Tick(ch index.Channel, player machine.Machine[period.Amiga, s3mVolume.Volume, s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning], tick int) error {
	left, right := int(e>>4), int(e&15)
	fineLeft := right == 15 && left != 0
	fineRight := left == 15 && right != 0
	if e == 0 || (tick == 0) != (fineLeft || fineRight) {
		return nil
	}

	delta := right * 4
	if fineLeft || right == 0 {
		delta = -left * 4
	}

	pan, err := player.GetChannelPan(ch)
	if err != nil {
		return err
	}

	return player.SetChannelPan(ch, pan.Fine().AddDelta(types.PanDelta(delta)))
}
