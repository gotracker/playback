package flac

import (
	"context"
	"errors"
	"io"
	"math"

	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/voice/pcm"
	codec "github.com/mewkiz/flac"
	"github.com/mewkiz/flac/frame"
)

type decoder struct {
	src    io.ReaderAt
	stream *codec.Stream
	block  *frame.Frame
	start  int
	scale  volume.Volume
}

func NewStream(src io.ReaderAt, length int, cfg pcm.StreamConfig) (*pcm.Stream, frequency.Frequency, error) {
	if src == nil {
		return nil, 0, errors.New("missing FLAC source")
	}

	dec := decoder{src: src}
	if err := dec.rewind(); err != nil {
		return nil, 0, err
	}

	info := dec.stream.Info
	if length == 0 && info.NSamples <= math.MaxInt {
		length = int(info.NSamples)
	}

	if length <= 0 || (info.NSamples != 0 && uint64(length) > info.NSamples) {
		return nil, 0, errors.New("FLAC stream needs a valid frame count")
	}

	dec.scale = volume.Volume(math.Ldexp(1, 1-int(info.BitsPerSample)))
	sample, err := pcm.NewStream(length, int(info.NChannels), cfg, dec.decode)
	return sample, frequency.Frequency(info.SampleRate), err
}

func (d *decoder) rewind() error {
	stream, err := codec.New(io.NewSectionReader(d.src, 0, math.MaxInt64))
	if err != nil {
		return err
	}

	d.stream, d.block, d.start = stream, nil, 0
	return nil
}

func (d *decoder) decode(ctx context.Context, first int, dst []volume.Matrix) error {
	if first < d.start {
		if err := d.rewind(); err != nil {
			return err
		}
	}

	channels := int(d.stream.Info.NChannels)
	for len(dst) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}

		if d.block == nil || first-d.start >= int(d.block.BlockSize) {
			if d.block != nil {
				d.start += int(d.block.BlockSize)
			}

			block, err := d.stream.Next()
			if err != nil {
				return err
			}

			if block.BitsPerSample == 0 {
				block.BitsPerSample = d.stream.Info.BitsPerSample
			}

			if err := block.Parse(); err != nil {
				return err
			}

			if block.BlockSize == 0 || len(block.Subframes) != channels {
				return errors.New("invalid FLAC block layout")
			}

			d.block = block
			continue
		}

		offset := first - d.start
		count := min(len(dst), int(d.block.BlockSize)-offset)
		for idx := range count {
			sample := volume.Matrix{Channels: channels}
			for lane, sub := range d.block.Subframes {
				sample.StaticMatrix[lane] = volume.Volume(sub.Samples[offset+idx]) * d.scale
			}

			dst[idx] = sample
		}

		first += count
		dst = dst[count:]
	}

	return nil
}
