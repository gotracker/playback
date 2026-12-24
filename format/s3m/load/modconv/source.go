package modconv

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"

	modfile "github.com/gotracker/goaudiofile/music/tracked/mod"
)

const maxPatternBlocks = 1 << 8

func Channels(sig string) int {
	if len(sig) != 4 {
		return 0
	}
	switch sig {
	case "M.K.", "M!K!", "PATT", "NSMS", "LARD", "FLT4", "EXO4":
		return 4
	case "FLT8", "EXO8":
		return 8
	}

	if sig[:3] == "TDZ" && sig[3] >= '1' && sig[3] <= '9' {
		return int(sig[3] - '0')
	}

	if sig[0] >= '1' && sig[0] <= '9' {
		if sig[1:] == "CHN" {
			return int(sig[0] - '0')
		}

		if sig[1] >= '0' && sig[1] <= '9' && (sig[2:] == "CH" || sig[2:] == "CN") {
			return int(sig[0]-'0')*10 + int(sig[1]-'0')
		}
	}

	return 0
}

func ReadSource(reader io.Reader) (*modfile.File, error) {
	var file modfile.File
	if err := binary.Read(reader, binary.LittleEndian, &file.Head); err != nil {
		return nil, err
	}

	sig := string(file.Head.Sig[:])
	channels := Channels(sig)
	if channels == 0 || int(file.Head.SongLen) > len(file.Head.Order) {
		return nil, errors.New("invalid MOD header")
	}

	width := channels
	if sig == "FLT8" || sig == "EXO8" {
		width = 4
		for idx := range file.Head.Order {
			file.Head.Order[idx] /= 2
		}
	}

	return readPayload(reader, &file, channels, width, maxPatternBlocks/(channels/width))
}

func readPayload(reader io.Reader, file *modfile.File, channels, width, maxPatterns int) (*modfile.File, error) {
	required := 1
	for _, order := range file.Head.Order[:file.Head.SongLen] {
		required = max(required, int(order)+1)
	}

	patternSize := len(modfile.Pattern{}) * channels * len(modfile.Channel{})
	var sampleSize int
	for _, header := range file.Head.Instrument {
		sampleSize += header.Len.Value()
	}

	maxPayload := int64(maxPatterns*patternSize + sampleSize)
	payloadSize := int64(-1)
	switch input := reader.(type) {
	case *bytes.Buffer:
		payloadSize = int64(input.Len())

	case io.Seeker:
		start, err := input.Seek(0, io.SeekCurrent)
		if err != nil {
			break
		}

		end, seekErr := input.Seek(0, io.SeekEnd)
		if seekErr != nil {
			if current, err := input.Seek(0, io.SeekCurrent); err == nil && current == start {
				break
			}
		}

		if _, err := input.Seek(start, io.SeekStart); err != nil {
			return nil, err
		}

		if seekErr == nil {
			if end < start {
				return nil, io.ErrUnexpectedEOF
			}

			payloadSize = end - start
		}
	}

	if payloadSize < 0 {
		payload, err := io.ReadAll(io.LimitReader(reader, maxPayload+1))
		if err != nil {
			return nil, err
		}

		payloadSize = int64(len(payload))
		reader = bytes.NewReader(payload)
	}

	if payloadSize > maxPayload {
		return nil, errors.New("MOD pattern data exceeds format limit")
	}

	patternBytes := int(payloadSize) - sampleSize
	if patternBytes < required*patternSize || patternBytes%patternSize != 0 {
		return nil, io.ErrUnexpectedEOF
	}

	count := patternBytes / patternSize
	file.Patterns = make([]modfile.Pattern, count)
	for idx := range file.Patterns {
		pattern := modfile.NewPattern(channels)
		for first := 0; first < channels; first += width {
			for _, row := range pattern {
				if err := binary.Read(reader, binary.BigEndian, row[first:first+width]); err != nil {
					return nil, err
				}
			}
		}

		file.Patterns[idx] = pattern
	}

	file.Samples = make([]modfile.SampleData, len(file.Head.Instrument))
	for idx, header := range file.Head.Instrument {
		file.Samples[idx] = make(modfile.SampleData, header.Len.Value())
		if _, err := io.ReadFull(reader, file.Samples[idx]); err != nil {
			return nil, err
		}
	}

	return file, nil
}
