package mixing

import (
	"slices"

	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
)

type pcmWriter struct {
	data      []byte
	offset    int
	stride    int
	formatter sampling.Formatter
}

func newPCMWriter(dst []byte, samples int, formatter sampling.Formatter) pcmWriter {
	stride := formatter.Size()
	size := samples * stride
	return pcmWriter{
		data:      slices.Grow(dst, size)[:len(dst)+size],
		offset:    len(dst),
		stride:    stride,
		formatter: formatter,
	}
}

func (writer *pcmWriter) write(samples []volume.Volume) {
	for _, sample := range samples {
		_ = writer.formatter.WriteAt(writer.data, int64(writer.offset), sample)
		writer.offset += writer.stride
	}
}
