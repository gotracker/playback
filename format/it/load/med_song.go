package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/gotracker/playback/player/feature"
	"golang.org/x/text/encoding/charmap"
)

const (
	medFileLimit   = 128 << 20
	medHeaderSize  = 52
	medSampleCount = 63
	medSampleSize  = 8
	medSongSize    = 284
	medExpSize     = 80
	medMaxTracks   = 64
	medMaxRows     = 256
	medMaxOrders   = 256
)

type medSong struct {
	data      []byte
	version   byte
	header    []byte
	settings  []byte
	samples   []byte
	expansion []byte
	blocks    []byte
	name      string
	synths    map[int]*medSynth
}

func medWord(field []byte) int {
	return int(binary.BigEndian.Uint16(field))
}

func medOffset(field []byte) int {
	return int(binary.BigEndian.Uint32(field))
}

func medRange(data []byte, offset, size int) []byte {
	if offset < medHeaderSize || size < 0 || offset > len(data)-size {
		return nil
	}

	return data[offset : offset+size : offset+size]
}

func medName(field []byte) string {
	name, _, _ := bytes.Cut(field, []byte{0})
	decoded, _ := charmap.ISO8859_1.NewDecoder().Bytes(name)
	return string(decoded)
}

func readMED(reader io.Reader, features []feature.Feature) (medSong, medSong, error) {
	var first, current medSong
	var prefix [medHeaderSize]byte
	if _, err := io.ReadFull(reader, prefix[:]); err != nil {
		return first, current, err
	}

	if string(prefix[:3]) != "MMD" || prefix[3] < '0' || prefix[3] > '3' {
		return first, current, errors.New("MED: expected MMD0 through MMD3")
	}

	selected := feature.SequenceIndex(features, 0)
	if selected < 0 || selected > int(prefix[51]) {
		return first, current, fmt.Errorf("MED: unavailable subsong %d", selected)
	}

	data, err := io.ReadAll(io.LimitReader(io.MultiReader(bytes.NewReader(prefix[:]), reader), medFileLimit+1))
	if err != nil {
		return first, current, err
	}

	if len(data) > medFileLimit {
		return first, current, errors.New("MED: module size limit exceeded")
	}

	var offset int
	for number := range selected + 1 {
		current, err = parseMEDSong(data, offset, prefix[3]-'0')
		if err != nil {
			return first, current, fmt.Errorf("MED subsong %d: %w",
				number,
				err)
		}

		if number == 0 {
			first = current
		}

		if number == selected {
			break
		}

		next := medOffset(current.expansion)
		if next < offset+medHeaderSize || next > len(data)-medHeaderSize {
			return first, current, errors.New("MED: invalid subsong link")
		}

		offset = next
	}

	return first, current, nil
}

func parseMEDSong(data []byte, offset int, version byte) (medSong, error) {
	header := data[offset : offset+medHeaderSize]
	if offset != 0 && string(header[:3]) != "MCN" && string(header[:3]) != "MMD" {
		return medSong{}, errors.New("invalid continuation header")
	}

	const sampleBytes = medSampleCount * medSampleSize
	fields := medRange(data, medOffset(header[8:]), sampleBytes+medSongSize)
	if fields == nil {
		return medSong{}, errors.New("invalid song offset")
	}

	settings := fields[sampleBytes:]
	count := medWord(settings)
	if count == 0 || count > 0x7fff || settings[283] > medSampleCount {
		return medSong{}, errors.New("invalid block or sample count")
	}

	blocks := medRange(data, medOffset(header[16:]), count*4)
	if blocks == nil {
		return medSong{}, errors.New("invalid block table")
	}

	expansion := make([]byte, medExpSize)
	if position := medOffset(header[32:]); position != 0 {
		expansion = medRange(data, position, medExpSize)
		if expansion == nil {
			return medSong{}, errors.New("invalid expansion offset")
		}
	}

	var name string
	if size := medOffset(expansion[48:]); size != 0 {
		text := medRange(data, medOffset(expansion[44:]), size)
		if text == nil {
			return medSong{}, errors.New("invalid song name")
		}

		name = medName(text[:min(size, 256)])
	}

	return medSong{
		data:      data,
		version:   version,
		header:    header,
		settings:  settings,
		samples:   fields[:sampleBytes],
		expansion: expansion,
		blocks:    blocks,
		name:      name,
	}, nil
}
