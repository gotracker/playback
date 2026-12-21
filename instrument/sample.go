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

	if channels == 2 {
		planeSize := frames * width
		interleaved := make([]byte, 2*planeSize)
		for src := 0; src < planeSize; src += width {
			copy(interleaved[2*src:], data[src:src+width])
			copy(interleaved[2*src+width:], data[planeSize+src:planeSize+src+width])
		}

		data = interleaved
	}

	return NewSample(data, frames, channels, format, features)
}

func NewSample(data []byte, length int, channels int, format pcm.SampleDataFormat, features []feature.Feature) (pcm.Sample, error) {
	sf := format
	for _, feat := range features {
		switch f := feat.(type) {
		case feature.PreConvertSamples:
			if f.Enabled {
				sf = f.DesiredFormat
			}
		}
	}

	if sf == format {
		// original format
		return pcm.NewSample(data, length, channels, format), nil
	}

	inSample := pcm.NewSample(data, length, channels, format)
	if sf != pcm.SampleDataFormatNative {
		// format conversion
		outSample, err := pcm.ConvertTo(inSample, sf)
		if err != nil {
			return nil, err
		}
		return outSample, nil
	}

	return pcm.DecodeNative(inSample)
}
