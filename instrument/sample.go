package instrument

import (
	"io"

	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/voice/pcm"
)

func NewPlanarSample(data []byte, frames, channels, width int, format pcm.SampleDataFormat, features []feature.Feature) (pcm.Sample, error) {
	if frames < 0 || (channels != 1 && channels != 2) || (width != 1 && width != 2) || frames > len(data)/(width*channels) {
		return nil, io.ErrUnexpectedEOF
	}

	target := SampleFormat(format, features)
	if channels == 2 {
		if target == pcm.SampleDataFormatNative {
			return pcm.DecodePlanarStereo(data, frames, width, format)
		}

		planeSize := frames * width
		interleaved := make([]byte, 2*planeSize)
		for src := 0; src < planeSize; src += width {
			copy(interleaved[2*src:], data[src:src+width])
			copy(interleaved[2*src+width:], data[planeSize+src:planeSize+src+width])
		}

		data = interleaved
	}

	return newSample(data, frames, channels, format, target)
}

func NewSample(data []byte, length int, channels int, format pcm.SampleDataFormat, features []feature.Feature) (pcm.Sample, error) {
	return newSample(data, length, channels, format, SampleFormat(format, features))
}

func SampleFormat(format pcm.SampleDataFormat, features []feature.Feature) pcm.SampleDataFormat {
	for _, feat := range features {
		if option, ok := feat.(feature.PreConvertSamples); ok && option.Enabled {
			format = option.DesiredFormat
		}
	}

	return format
}

func newSample(data []byte, length, channels int, format, target pcm.SampleDataFormat) (pcm.Sample, error) {
	sample := pcm.NewSample(data, length, channels, format)
	switch target {
	case format:
		return sample, nil
	case pcm.SampleDataFormatNative:
		return pcm.DecodeNative(sample)
	default:
		return pcm.ConvertTo(sample, target)
	}
}
