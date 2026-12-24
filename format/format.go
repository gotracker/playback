package format

import (
	"errors"
	"io"
	"os"
	"strings"

	"github.com/gotracker/playback/format/it"
	itLoad "github.com/gotracker/playback/format/it/load"
	"github.com/gotracker/playback/format/mod"
	"github.com/gotracker/playback/format/s3m"
	"github.com/gotracker/playback/format/s3m/load/modconv"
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
	suffixes   []string
	loader     Format
	recognizes func([]byte) bool
}

var supportedFormats = []formatEntry{
	{[]string{"xm"}, xm.XM, func(header []byte) bool { return len(header) >= 17 && string(header[:17]) == "Extended Module: " }},
	{[]string{"mptm"}, it.MPTM, itLoad.MPTMHeader},
	{[]string{"it"}, it.IT, func(header []byte) bool { return len(header) >= 4 && string(header[:4]) == "IMPM" }},
	{[]string{"s3m"}, s3m.S3M, func(header []byte) bool { return len(header) >= 48 && string(header[44:48]) == "SCRM" }},
	{[]string{"mod"}, mod.MOD, recognizesMOD},
	{[]string{"m15", "stk"}, mod.STK, nil},
}

var errUnsupported = errors.New("unsupported format")

func recognizesMOD(header []byte) bool {
	if len(header) < 1084 {
		return false
	}

	return modconv.Channels(string(header[1080:1084])) != 0
}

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

	failures := make([]error, len(supportedFormats))
	for idx, entry := range supportedFormats {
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

		if format == "" && errors.Is(err, itLoad.ErrNotMPTM) {
			continue
		}

		failures[idx] = err
	}

	if _, err := r.Seek(pos, io.SeekStart); err != nil {
		return nil, nil, err
	}

	var header [1084]byte
	var size int
	if format == "" {
		size, err = io.ReadFull(r, header[:])
		if _, seekErr := r.Seek(pos, io.SeekStart); seekErr != nil {
			return nil, nil, seekErr
		}

		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return nil, nil, err
		}
	}

	for idx, failure := range failures {
		recognizes := supportedFormats[idx].recognizes
		if failure != nil && (format != "" || recognizes != nil && recognizes(header[:size])) {
			return nil, nil, failure
		}
	}

	return nil, nil, errUnsupported
}
