package modconv

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"

	modfile "github.com/gotracker/goaudiofile/music/tracked/mod"
)

const (
	maxPatternBlocks = 1 << 8
	wowChannels      = 8
)

func noiseTrackerMarker(sig string) bool {
	return sig == "N.T." || sig == "M&K!" || sig == "FEST"
}

func amigaPeriod(period modfile.Period) bool {
	if period == 0 || period == 0xfff {
		return true
	}

	note := modPeriodToNote(period * 4)
	return note >= 0x30 && note <= 0x5b
}

func IsNoiseTracker(file *modfile.File) bool {
	sig := string(file.Head.Sig[:])
	marked := noiseTrackerMarker(sig)
	if !marked && sig != "M.K." || file.Head.SongLen == 0 || len(file.Patterns) == 0 || len(file.Patterns[0][0]) != 4 {
		return false
	}

	for _, sample := range file.Head.Instrument {
		if sample.Volume > 64 || !marked && (sample.Len == 0 && sample.Volume == 64 || sample.Len.Value() > 65535) {
			return false
		}
	}

	for _, pattern := range file.Patterns {
		var hasBreak bool
		for _, row := range pattern {
			for _, cell := range row {
				if cell[0]&0xe0 != 0 {
					return false
				}

				if marked {
					continue
				}

				if !amigaPeriod(cell.Period()) {
					return false
				}

				switch cell.Effect() {
				case 7, 8, 9:
					return false

				case 0x0d:
					if hasBreak || cell.EffectParameter() != 0 {
						return false
					}

					hasBreak = true

				case 0x0e:
					if cell.EffectParameter() > 1 {
						return false
					}

				case 0x0f:
					if cell.EffectParameter() > 0x1f {
						return false
					}
				}
			}
		}
	}

	return true
}

func Channels(sig string) int {
	if len(sig) != 4 {
		return 0
	}
	if noiseTrackerMarker(sig) {
		return 4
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
	return readSource(reader, true)
}

func ReadFixedLayout(reader io.Reader) (*modfile.File, error) {
	return readSource(reader, false)
}

func readSource(reader io.Reader, detectWOW bool) (*modfile.File, error) {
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

	source, err := readPayload(reader, &file, channels, width, maxPatternBlocks/(channels/width), detectWOW)
	if err != nil {
		return nil, err
	}

	if noiseTrackerMarker(sig) && !IsNoiseTracker(source) {
		return nil, errors.New("invalid NoiseTracker module")
	}

	return source, nil
}

func wowPatternCount(header *modfile.ModuleHeader) int {
	if string(header.Sig[:]) != "M.K." || header.RestartPos != 0 || header.SongLen == 0 {
		return 0
	}

	var hasSample bool
	for _, sample := range header.Instrument {
		if sample.FineTune != 0 || sample.Len != 0 && sample.Volume != 64 {
			return 0
		}

		hasSample = hasSample || sample.Len != 0
	}

	if !hasSample {
		return 0
	}

	var count int
	for _, order := range header.Order {
		if int(order) < len(header.Order) {
			count = max(count, int(order)+1)
		}
	}

	return count
}

func validWOWBlock(block []byte) bool {
	const invalidLimit = 16
	var invalid int
	for offset := 0; offset < len(block); offset += len(modfile.Channel{}) {
		if block[offset]&0xe0 != 0 {
			invalid++
		}
	}

	return invalid <= invalidLimit
}

func hasWOWEvents(patterns []byte) bool {
	const rowSize = wowChannels * len(modfile.Channel{})
	for offset := 0; offset < len(patterns); offset += rowSize {
		for _, value := range patterns[offset+rowSize/2 : offset+rowSize] {
			if value != 0 {
				return true
			}
		}
	}

	return false
}

func IsWOW(file *modfile.File) bool {
	return string(file.Head.Sig[:]) == "M.K." && len(file.Patterns) != 0 && len(file.Patterns[0][0]) == wowChannels
}

func readPayload(reader io.Reader, file *modfile.File, channels, width, maxPatterns int, detectWOW bool) (*modfile.File, error) {
	required := 1
	for _, order := range file.Head.Order[:file.Head.SongLen] {
		required = max(required, int(order)+1)
	}

	patternSize := len(modfile.Pattern{}) * channels * len(modfile.Channel{})
	var sampleSize int
	for _, header := range file.Head.Instrument {
		sampleSize += header.Len.Value()
	}

	var wowCount int
	if detectWOW {
		wowCount = wowPatternCount(&file.Head)
	}

	maxPayload := int64(maxPatterns*patternSize + sampleSize)
	if wowCount*2 == maxPatterns {
		maxPayload++
	}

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
	if wowCount >= required && patternBytes&^1 == wowCount*2*patternSize {
		patternBytes &^= 1
		probe := make([]byte, patternBytes)
		if _, err := io.ReadFull(reader, probe); err != nil {
			return nil, err
		}

		reader = io.MultiReader(bytes.NewReader(probe), reader)
		half := patternBytes / 2
		if !validWOWBlock(probe[half : half+patternSize]) {
			patternBytes = half
		} else if hasWOWEvents(probe) || len(bytes.Trim(probe[half:], "\x00")) != 0 {
			channels, width = wowChannels, wowChannels
			patternSize *= 2
		}
	}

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
