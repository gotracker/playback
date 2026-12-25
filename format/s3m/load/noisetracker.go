package load

import (
	"io"

	"github.com/gotracker/playback/format/s3m/load/modconv"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

func NoiseTracker(reader io.Reader, features []feature.Feature) (song.Data, error) {
	source, err := modconv.ReadFixedLayout(reader)
	if err != nil {
		return nil, err
	}

	if !modconv.IsNoiseTracker(source) {
		return nil, errInvalidModule
	}

	return convertMOD(source, features)
}
