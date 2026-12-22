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
	return appendPCM(dst, len(src), out.Channels, out.Formatter, func(index int) volume.Matrix {
		return src[index].Apply(out.Gain).ToChannels(out.Channels)
	})
}

func appendPCM(dst []byte, frames, channels int, formatter sampling.Formatter, frameAt func(int) volume.Matrix) []byte {
	stride := formatter.Size()
	offset := len(dst)
	size := frames * channels * stride
	dst = slices.Grow(dst, size)[:offset+size]
	for index := range frames {
		mixed := frameAt(index)
		for channel := range channels {
			_ = formatter.WriteAt(dst, int64(offset), mixed.Get(channel))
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
	encoder, _ := out.Formatter.(interface {
		EncodeSample(volume.Volume) [8]byte
	})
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

			var remaining []byte
			if encoder != nil && stride <= 8 {
				sample := encoder.EncodeSample(mixed.Get(channel))
				remaining = sample[:stride]
			} else {
				if scratch == nil {
					scratch = make([]byte, stride)
				}

				_ = out.Formatter.WriteAt(scratch, 0, mixed.Get(channel))
				remaining = scratch
			}

			for len(remaining) > 0 && hasSpace() {
				written := copy(dst, remaining)
				dst, remaining = dst[written:], remaining[written:]
			}
		}
	}
}
