package mixing

import "github.com/gotracker/playback/mixing/volume"

type outputWidth[Block any] struct {
	separation float32
	apply      func(Block, float32)
	gain       volume.Volume
	prefix     []volume.Volume
}

func (width outputWidth[Block]) process(block Block) {
	if width.apply != nil {
		width.apply(block, width.separation)
	}
}
