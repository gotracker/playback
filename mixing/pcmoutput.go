package mixing

import (
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
)

type PCMOutput struct {
	Channels  int
	Gain      volume.Volume
	Formatter sampling.Formatter
}

func (out PCMOutput) MixTo(dst []byte, src MixBuffer) []byte {
	writer := newPCMWriter(dst, len(src)*out.Channels, out.Formatter)
	for _, frame := range src {
		mixed := frame.Apply(out.Gain).ToChannels(out.Channels)
		writer.write(mixed.StaticMatrix[:out.Channels])
	}

	return writer.data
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
