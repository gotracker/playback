package mixing

import (
	"slices"

	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
)

type PCMOutput struct {
	Channels  int
	Gain      volume.Volume
	Formatter sampling.Formatter
}

func (out PCMOutput) MixTo(dst []byte, src MixBuffer) []byte {
	stride := out.Formatter.Size()
	offset := len(dst)
	size := len(src) * out.Channels * stride
	dst = slices.Grow(dst, size)[:offset+size]
	for _, frame := range src {
		mixed := frame.Apply(out.Gain).ToChannels(out.Channels)
		for channel := range out.Channels {
			_ = out.Formatter.WriteAt(dst, int64(offset), mixed.Get(channel))
			offset += stride
		}
	}

	return dst
}

func (out PCMOutput) writeBuffers(buffers [][]byte, src MixBuffer) {
	var dst, scratch []byte
	hasSpace := func() bool {
		for len(dst) == 0 && len(buffers) > 0 {
			dst, buffers = buffers[0], buffers[1:]
		}

		return len(dst) != 0
	}

	stride := out.Formatter.Size()
	for _, frame := range src {
		mixed := frame.Apply(out.Gain)
		channels := mixed.Channels
		if out.Channels != 0 {
			channels = out.Channels
			mixed = mixed.ToChannels(channels)
		}

		for channel := range channels {
			if !hasSpace() {
				return
			}

			if len(dst) >= stride {
				_ = out.Formatter.WriteAt(dst, 0, mixed.Get(channel))
				dst = dst[stride:]
				continue
			}

			if scratch == nil {
				scratch = make([]byte, stride)
			}

			_ = out.Formatter.WriteAt(scratch, 0, mixed.Get(channel))
			for remaining := scratch; len(remaining) > 0 && hasSpace(); {
				written := copy(dst, remaining)
				dst, remaining = dst[written:], remaining[written:]
			}
		}
	}
}
