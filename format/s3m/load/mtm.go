package load

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"strings"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	mtmHeaderSize   = 66
	mtmSampleSize   = 37
	mtmOrderSize    = 128
	mtmMaxChannels  = 32
	mtmMaxRows      = 64
	mtmCellSize     = 3
	mtmTrackSize    = mtmCellSize * mtmMaxRows
	mtmPatternSize  = 2 * mtmMaxChannels
	mtmDefaultSpeed = 6
	mtmDefaultBPM   = 125
)

func MTM(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [mtmHeaderSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	rows, channels := int(header[32]), int(header[33])
	if string(header[:3]) != "MTM" || header[3] >= 0x20 || header[27] >= mtmOrderSize || rows > mtmMaxRows || channels == 0 || channels > mtmMaxChannels {
		return nil, errInvalidModule
	}

	if rows == 0 {
		rows = mtmMaxRows
	}

	trackCount := int(binary.LittleEndian.Uint16(header[24:]))
	patternCount, orderCount := int(header[26])+1, int(header[27])+1
	commentSize, sampleCount := int(binary.LittleEndian.Uint16(header[28:])), int(header[30])
	body, err := amfBody(reader)
	if err != nil {
		return nil, err
	}

	if len(body) < sampleCount*mtmSampleSize+mtmOrderSize+trackCount*mtmTrackSize+patternCount*mtmPatternSize+commentSize {
		return nil, io.ErrUnexpectedEOF
	}

	stream := bytes.NewBuffer(body)
	bank := stream.Next(sampleCount * mtmSampleSize)
	orders := stream.Next(mtmOrderSize)[:orderCount]
	tracks := stream.Next(trackCount * mtmTrackSize)
	assignments := stream.Next(patternCount * mtmPatternSize)
	stream.Next(commentSize)

	var playable bool
	for position, order := range orders {
		if order == byte(index.InvalidPattern) {
			orders = orders[:position]
			break
		}

		if order == byte(index.NextPattern) {
			continue
		}

		if int(order) >= patternCount {
			return nil, errInvalidModule
		}

		playable = true
	}

	if !playable {
		return nil, errInvalidModule
	}

	samples := make([]s3mfile.SCRSFull, sampleCount)
	for number := range samples {
		slot := bank[number*mtmSampleSize:][:mtmSampleSize]
		samples[number], err = mtmSample(slot, stream)
		if err != nil {
			return nil, err
		}
	}

	patterns := make([]song.Pattern, patternCount)
	for number := range patterns {
		pattern := importedPattern(rows, channels)
		mapping := assignments[number*mtmPatternSize:][:mtmPatternSize]
		for lane := range channels {
			track := int(binary.LittleEndian.Uint16(mapping[lane*2:]))
			if track == 0 {
				continue
			}

			if track > trackCount {
				return nil, errInvalidModule
			}

			start := (track - 1) * mtmTrackSize
			for row, target := range pattern {
				offset := start + row*mtmCellSize
				mtmCell(target.(layout.Row), lane, tracks[offset:offset+mtmCellSize])
			}
		}

		patterns[number] = pattern
	}

	mtmTiming(patterns)
	data, err := importedSong(orders, mtmDefaultSpeed, mtmDefaultBPM, channels, 0, samples, false, features)
	if err != nil {
		return nil, err
	}

	name, _, _ := bytes.Cut(header[4:24], []byte{0})
	data.Name = strings.TrimSpace(string(name))
	data.Patterns = patterns
	data.ChannelSettings[0].Memory.Shared.ModCompatibility = true
	for lane := range data.ChannelSettings {
		data.ChannelSettings[lane].InitialPanning = panning.FromMOD((header[34+lane]&15)*16 + 8)
	}

	return data, nil
}

func mtmSample(slot []byte, stream *bytes.Buffer) (s3mfile.SCRSFull, error) {
	dword := binary.LittleEndian.Uint32
	size, start, end := dword(slot[22:]), dword(slot[26:]), dword(slot[30:])
	wide := slot[36]&1 != 0
	if size > uint32(stream.Len()) {
		return s3mfile.SCRSFull{}, io.ErrUnexpectedEOF
	}

	pcm := stream.Next(int(size))
	if size <= 2 {
		pcm = nil
	}

	if end > 0 {
		end = min(size, end-1)
	}

	if end <= start || end-start <= 4 {
		start, end = 0, 0
	}

	if wide {
		start, end = start/2, end/2
		pcm = pcm[:len(pcm)&^1]
	}

	fine := int8(slot[34])
	rate := uint32(math.Round(8363 * math.Exp2(float64(fine)/96)))
	return amfPCM(pcm, slot[:22], rate, slot[35], start, end, wide), nil
}

func mtmCell(row layout.Row, lane int, cell []byte) {
	pitch, instrument := cell[0]>>2, (cell[0]&3)<<4|cell[1]>>4
	if pitch != 0 || instrument != 0 {
		note := s3mfile.EmptyNote
		if pitch != 0 {
			note = amfPitch(24 + int(pitch))
		}

		setNote(row, lane, note, instrument)
	}

	effect, param := cell[1]&15, cell[2]
	switch effect {
	case 0, 0x0f:
		if param == 0 {
			return
		}
	case 8:
		return
	case 0x0a:
		if param&0xf0 != 0 {
			param &= 0xf0
		}
	case 0x0e:
		switch param >> 4 {
		case 0, 3, 4, 6, 7, 15:
			return
		}
	}

	asylumEffect(row, lane, effect, param)
}

func mtmTiming(patterns []song.Pattern) {
	var speedRows, tempoRows []*song.Row
	for _, pattern := range patterns {
		for number, target := range pattern {
			row := target.(layout.Row)
			var speed, tempo bool
			for _, cell := range row {
				switch cell.Command + '@' {
				case 'A':
					speed = true
				case 'T':
					tempo = true
				}
			}

			switch {
			case speed && tempo:
				return
			case speed:
				speedRows = append(speedRows, &pattern[number])
			case tempo:
				tempoRows = append(tempoRows, &pattern[number])
			}
		}
	}

	if len(speedRows) == 0 || len(tempoRows) == 0 {
		return
	}

	for _, row := range speedRows {
		stmExtraCommand(row, 'T', mtmDefaultBPM)
	}

	for _, row := range tempoRows {
		stmExtraCommand(row, 'A', mtmDefaultSpeed)
	}
}
