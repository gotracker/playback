package mixing

type outputWidth[Block any] struct {
	separation float32
	apply      func(Block, float32)
}

func (width outputWidth[Block]) process(block Block) {
	if width.apply != nil {
		width.apply(block, width.separation)
	}
}
