package load

import (
	"bytes"
	"encoding/binary"
	"io"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	stxHeaderSize  = 64
	stxSampleSize  = 80
	stxOrderSize   = 5
	stxChannelSize = 32
	stxNewPattern  = 0x1a
	stxMaxPattern  = 0x840
	stxMaxSamples  = 96
)

func LooksLikeSTX(header []byte) bool {
	if len(header) < stxHeaderSize || string(header[60:64]) != "SCRM" || !stmHeaderValid(header[20:28], header[42]) {
		return false
	}

	word, dword := binary.LittleEndian.Uint16, binary.LittleEndian.Uint32
	size := word(header[28:])
	if size != stxNewPattern && (size < stmRows || size > stxMaxPattern) {
		return false
	}

	patterns, samples, orders := word(header[48:]), word(header[50:]), word(header[52:])
	return word(header[30:]) == 0 && dword(header[38:]) == 0 && dword(header[44:]) == 1 &&
		patterns > 0 && patterns <= stmMaxPatterns && samples <= stxMaxSamples &&
		orders > 0 && (orders <= 0x81 || orders == 0x101)
}

func STX(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [stxHeaderSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	if !LooksLikeSTX(header[:]) {
		return nil, errInvalidModule
	}

	raw, err := amfBody(io.MultiReader(bytes.NewReader(header[:]), reader))
	if err != nil {
		return nil, err
	}

	word := func(offset int) int { return int(binary.LittleEndian.Uint16(raw[offset:])) }
	patTable, instTable, channels := word(32)*16, word(34)*16, word(36)*16
	patCount, instCount, orderCount := word(48), word(50), word(52)
	if patTable < stxHeaderSize || patTable+2*patCount > len(raw) ||
		instCount > 0 && (instTable < stxHeaderSize || instTable+2*instCount > len(raw)) ||
		channels < stxHeaderSize || channels+stxChannelSize+stxOrderSize*orderCount > len(raw) {
		return nil, errInvalidModule
	}

	sequence := make([]byte, orderCount)
	for position := range sequence {
		sequence[position] = raw[channels+stxChannelSize+position*stxOrderSize]
	}

	orders, err := stmOrders(sequence, patCount)
	if err != nil {
		return nil, err
	}

	boundaries := []int{patTable, instTable, channels, len(raw)}
	samples := make([]s3mfile.SCRSFull, instCount)
	budget := amfMaxBytes
	for number := range samples {
		offset := word(instTable+number*2) * 16
		if offset == 0 {
			samples[number].Ancillary = &s3mfile.SCRSNoneHeader{}
			continue
		}

		if offset < stxHeaderSize || offset+stxSampleSize > len(raw) {
			return nil, errInvalidModule
		}

		boundaries = append(boundaries, offset)
		header, err := s3mfile.ReadSCRS(bytes.NewReader(raw[offset : offset+stxSampleSize]))
		if err != nil {
			return nil, err
		}

		samples[number].SCRS = *header
		if header.Head.Type == s3mfile.SCRSTypeNone {
			continue
		}

		pcm, ok := header.Ancillary.(*s3mfile.SCRSDigiplayerHeader)
		if !ok || pcm.PackingScheme != s3mfile.PackingUnpacked {
			return nil, errInvalidModule
		}

		if pcm.SampleName[0] == 0 {
			copy(pcm.SampleName[:], header.Head.Filename[:])
		}

		pcm.Volume = min(pcm.Volume, 64)
		size := uint64(fullValue(pcm.Length))
		if size == 0 {
			continue
		}

		if pcm.Flags.Is16BitSample() {
			size *= 2
		}

		if pcm.Flags.IsStereo() {
			size *= 2
		}

		start := pcm.MemSeg.Offset()
		if start < stxHeaderSize || size > uint64(budget) || start > len(raw)-int(size) {
			return nil, errInvalidModule
		}

		boundaries = append(boundaries, start)
		samples[number].Sample = raw[start : start+int(size)]
		budget -= int(size)
	}

	offsets := make([]int, patCount)
	for number := range offsets {
		offset := word(patTable+number*2) * 16
		if offset < stxHeaderSize || offset > len(raw)-stmRows {
			return nil, errInvalidModule
		}

		offsets[number] = offset
		boundaries = append(boundaries, offset)
	}

	prefixed := word(28) != stxNewPattern && word(offsets[0]) == word(28)
	patterns := make([]song.Pattern, patCount)
	for number, offset := range offsets {
		end := len(raw)
		for _, next := range boundaries {
			if next > offset {
				end = min(end, next)
			}
		}

		limit := stxMaxPattern
		if prefixed {
			limit = word(offset)
			offset += 2
			if limit < stmRows || limit > stxMaxPattern || limit > end-offset+2 {
				return nil, errInvalidModule
			}
		}

		patterns[number], err = stxPattern(raw[offset:min(offset+limit, end)], instCount)
		if err != nil {
			return nil, err
		}
	}

	return stmSong(header[:20], orders, header[43], stmPackedVersion, header[42], patterns, samples, features)
}

func stxPattern(raw []byte, instruments int) (song.Pattern, error) {
	stream := bytes.NewBuffer(raw)
	pattern := importedPattern(stmRows, stmChannels)
	for _, target := range pattern {
		row := target.(layout.Row)
		for {
			flags, err := stream.ReadByte()
			if err != nil {
				return nil, io.ErrUnexpectedEOF
			}

			if flags == 0 {
				break
			}

			lane := int(flags & 31)
			if flags&0x20 != 0 {
				event := stream.Next(2)
				if len(event) != 2 {
					return nil, io.ErrUnexpectedEOF
				}

				if lane < stmChannels {
					if int(event[1]) > instruments {
						return nil, errInvalidModule
					}

					stmNote(row, lane, event[0], event[1])
				}
			}

			if flags&0x40 != 0 {
				level, err := stream.ReadByte()
				if err != nil {
					return nil, io.ErrUnexpectedEOF
				}

				if lane < stmChannels {
					setVolume(row, lane, min(level, 64))
				}
			}

			if flags&0x80 != 0 {
				effect := stream.Next(2)
				if len(effect) != 2 {
					return nil, io.ErrUnexpectedEOF
				}

				if lane < stmChannels {
					stmCommand(row, lane, effect[0], effect[1])
				}
			}
		}
	}

	stmEffects(pattern, stmPackedVersion)
	return pattern, nil
}
