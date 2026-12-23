package machine

import (
	"slices"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/output"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/voice/mixer"
)

type renderBuffers struct {
	global     globalRamp
	swapOffset mixing.SampleOffsets
	swapStem   mixing.MixBuffer
	workerRate int
	lastGain   volume.Volume
	row        render.RowRender
	result     output.PremixData
	center     mixing.PanBuffer
	unity      volume.Matrix
	slots      []mixer.Buffer
	data       mixing.ChannelData
}

func (buf *renderBuffers) mixSwapOffset(frame renderFrame, stems mixing.ChannelData) mixing.ChannelData {
	var stem mixing.MixBuffer
	if frame.buffers != nil {
		stem = buf.swapStem
	}

	stem.Reset(frame.details.Samples)
	if frame.buffers != nil {
		buf.swapStem = stem
	}

	buf.swapOffset.MixStem(stem)

	return append(stems, mixing.Data{
		Data:       stem,
		PanMatrix:  frame.centerAheadPan,
		Volume:     1,
		SamplesLen: len(stem),
	})
}

func (buf *renderBuffers) prepare(slots int) {
	if len(buf.slots) < slots {
		buf.slots = slices.Grow(buf.slots, slots-len(buf.slots))[:slots]
		buf.data = make(mixing.ChannelData, slots)
	}
}
