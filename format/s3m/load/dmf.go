package load

import (
	"bytes"
	"encoding/binary"
	"io"
	"strings"

	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	dmfHeaderSize  = 66
	dmfMaxTracks   = 32
	dmfMaxPatterns = 1024
	dmfRowsPerPart = 256
)

func XTracker(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [dmfHeaderSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	version := header[4]
	if string(header[:4]) != "DDMF" || version == 0 || version > 10 {
		return nil, errInvalidModule
	}

	body, err := amfBody(reader)
	if err != nil {
		return nil, err
	}

	chunks, err := dmfChunks(body, version)
	if err != nil {
		return nil, err
	}

	patterns, tracks, err := dmfPatterns(chunks["PATT"], version)
	if err != nil {
		return nil, err
	}

	sequence, restart, loopEnd, err := dmfSequence(chunks["SEQU"], version)
	if err != nil {
		return nil, err
	}

	state := dmfState{ticks: 32, speed: 6, bpm: 120}
	var orders []byte
	var decoded []song.Pattern
	var first index.Order
	channels := tracks + 1
	remaining := amfMaxCells
	for order, number := range sequence {
		if int(number) >= len(patterns) {
			return nil, errInvalidModule
		}

		if order == restart {
			first = index.Order(len(orders))
		}

		source := patterns[number]
		rows := source.rows
		parts := (rows + dmfRowsPerPart - 1) / dmfRowsPerPart
		remaining -= rows * (tracks + 1)
		if remaining < 0 || len(orders)+parts > int(index.NextPattern) {
			return nil, errInvalidModule
		}

		pattern, err := state.pattern(source, tracks)
		if err != nil {
			return nil, err
		}

		if order == loopEnd && (restart != 0 || loopEnd != len(sequence)-1) {
			pattern[rows-1] = dmfGlobal(pattern[rows-1].(layout.Row), 'B', byte(first))
		}

		for _, row := range pattern {
			channels = max(channels, len(row.(layout.Row)))
		}

		for len(pattern) != 0 {
			end := min(dmfRowsPerPart, len(pattern))
			orders = append(orders, byte(len(decoded)))
			decoded = append(decoded, pattern[:end:end])
			pattern = pattern[end:]
		}
	}

	samples, err := dmfSamples(chunks["SMPI"], chunks["SMPD"], version)
	if err != nil {
		return nil, err
	}

	data, err := importedSong(orders, 6, 120, channels, 0, samples, true, features)
	if err != nil {
		return nil, err
	}

	data.Name = strings.TrimRight(string(header[13:43]), " \x00")
	data.RestartOrder = first
	data.Patterns = decoded
	return data, nil
}

func dmfChunks(body []byte, version byte) (map[string][]byte, error) {
	chunks := make(map[string][]byte, 4)
	for len(body) != 0 {
		if len(body) >= 4 && string(body[:4]) == "ENDE" {
			break
		}

		if len(body) < 8 {
			return nil, io.ErrUnexpectedEOF
		}

		id := string(body[:4])
		size := uint64(binary.LittleEndian.Uint32(body[4:]))
		body = body[8:]
		if id == "SEQU" && (version == 3 || version == 4) {
			size += uint64(version-2) * 2
		} else if id == "SMPD" && version < 8 && size != uint64(len(body)) {
			body = bytes.TrimSuffix(body, []byte("ENDE"))
			size = uint64(len(body))
		}

		if size > uint64(len(body)) {
			return nil, io.ErrUnexpectedEOF
		}

		switch id {
		case "SEQU", "PATT", "SMPI", "SMPD":
			if _, exists := chunks[id]; exists {
				return nil, errInvalidModule
			}

			chunks[id] = body[:size:size]
		}

		body = body[size:]
	}

	return chunks, nil
}

func dmfSequence(raw []byte, version byte) ([]uint16, int, int, error) {
	var restart int
	end := 0xffff
	if version >= 3 && len(raw) >= 2 {
		restart = int(binary.LittleEndian.Uint16(raw))
		raw = raw[2:]
	}

	if version >= 4 && len(raw) >= 2 {
		end = int(binary.LittleEndian.Uint16(raw))
		raw = raw[2:]
		if version == 4 && end == 0 {
			end = 0xffff
		}
	}

	count := len(raw) / 2
	if len(raw)%2 != 0 || count == 0 || count > int(index.NextPattern) {
		return nil, 0, 0, errInvalidModule
	}

	end = min(end, count-1)
	if restart > end {
		restart = 0
	}

	orders := make([]uint16, count)
	for number := range orders {
		orders[number] = binary.LittleEndian.Uint16(raw[number*2:])
	}

	return orders, restart, end, nil
}

type dmfPattern struct {
	tracks int
	beat   int
	rows   int
	events []byte
}

func dmfPatterns(raw []byte, version byte) ([]dmfPattern, int, error) {
	if len(raw) < 3 {
		return nil, 0, io.ErrUnexpectedEOF
	}

	count, tracks := int(binary.LittleEndian.Uint16(raw)), int(raw[2])
	if count == 0 || count > dmfMaxPatterns || tracks == 0 || tracks > dmfMaxTracks {
		return nil, 0, errInvalidModule
	}

	headerSize := 8
	if version < 3 {
		headerSize++
	}

	buf := bytes.NewBuffer(raw[3:])
	patterns := make([]dmfPattern, count)
	for number := range patterns {
		header := buf.Next(headerSize)
		if len(header) != headerSize {
			return nil, 0, io.ErrUnexpectedEOF
		}

		pattern := &patterns[number]
		pattern.tracks = int(header[0])
		if version >= 6 {
			pattern.beat = int(header[1] >> 4)
		}

		pattern.rows = int(binary.LittleEndian.Uint16(header[headerSize-6:]))
		size := binary.LittleEndian.Uint32(header[headerSize-4:])
		if pattern.tracks > tracks || pattern.rows == 0 || size > uint32(buf.Len()) {
			return nil, 0, errInvalidModule
		}

		pattern.events = buf.Next(int(size))
	}

	return patterns, tracks, nil
}
