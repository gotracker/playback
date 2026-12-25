package format

import (
	"io"
	"os"

	"github.com/gotracker/playback/format/common"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

type importer struct {
	common.Format
	decode func(io.Reader, []feature.Feature) (song.Data, error)
}

func (loader *importer) Load(filename string, features []feature.Feature) (song.Data, error) {
	file, err := os.Open(filename)
	if err != nil {
		return nil, err
	}

	defer file.Close()
	return loader.LoadFromReader(file, features)
}

func (loader *importer) LoadFromReader(reader io.Reader, features []feature.Feature) (song.Data, error) {
	return loader.decode(reader, features)
}
