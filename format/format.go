package format

import (
	"errors"
	"io"
	"os"
	"strings"

	"github.com/gotracker/playback/format/it"
	"github.com/gotracker/playback/format/mod"
	"github.com/gotracker/playback/format/s3m"
	"github.com/gotracker/playback/format/xm"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/song"
)

// Format is an interface to a music file format loader
type Format interface {
	Load(filename string, features []feature.Feature) (song.Data, error)
	LoadFromReader(r io.Reader, features []feature.Feature) (song.Data, error)
	ConvertFeaturesToSettings(us *settings.UserSettings, features []feature.Feature) error
}

type formatEntry struct {
	suffixes []string
	loader   Format
}

var supportedFormats = []formatEntry{
	{[]string{"xm"}, xm.XM},
	{[]string{"it"}, it.IT},
	{[]string{"s3m"}, s3m.S3M},
	{[]string{"mod"}, mod.MOD},
}

var errUnsupported = errors.New("unsupported format")

func (entry formatEntry) matches(hint string) bool {
	if hint == "" {
		return true
	}

	for _, suffix := range entry.suffixes {
		if strings.EqualFold(suffix, strings.TrimPrefix(hint, ".")) {
			return true
		}
	}

	return false
}

// Load loads a file into a playback manager
func Load(filename string, features ...feature.Feature) (song.Data, Format, error) {
	file, err := os.Open(filename)
	if err != nil {
		return nil, nil, err
	}

	defer file.Close()
	return LoadFromReader("", file, features...)
}

// LoadFromReader loads a song file on a reader into a playback manager
func LoadFromReader(format string, r io.ReadSeeker, features ...feature.Feature) (song.Data, Format, error) {
	pos, err := r.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, nil, err
	}

	var firstErr error
	for _, entry := range supportedFormats {
		if !entry.matches(format) {
			continue
		}

		if _, err := r.Seek(pos, io.SeekStart); err != nil {
			return nil, nil, err
		}

		data, err := entry.loader.LoadFromReader(r, features)
		if err == nil {
			return data, entry.loader, nil
		}

		if firstErr == nil {
			firstErr = err
		}
	}

	if _, err := r.Seek(pos, io.SeekStart); err != nil {
		return nil, nil, err
	}

	if format != "" && firstErr != nil {
		return nil, nil, firstErr
	}

	return nil, nil, errUnsupported
}
