package mixing

import "github.com/gotracker/playback/mixing/sampling"

type StereoPCMOutput struct {
	Channels  int
	Formatter sampling.Formatter
}

func (out StereoPCMOutput) MixTo(dst []byte, src []StereoFrame) []byte {
	writer := newPCMWriter(dst, len(src)*out.Channels, out.Formatter)
	if out.Channels == 2 {
		for _, pair := range src {
			writer.write(pair[:])
		}
		return writer.data
	}

	for _, pair := range src {
		mixed := pair.ToChannels(out.Channels)
		writer.write(mixed.StaticMatrix[:out.Channels])
	}

	return writer.data
}
