package load

import (
	"bytes"
	"encoding/binary"
	"io"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

func MASI(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [12]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	if string(header[:4]) != "PSM " || string(header[8:]) != "FILE" {
		return nil, errInvalidModule
	}

	input, err := dsmReadSized(reader, binary.LittleEndian.Uint32(header[4:]))
	if err != nil {
		return nil, err
	}

	var title string
	var mainSong bool
	var playlists []psmPlaylist
	var patterns, samples [][]byte
	var channels int
	for len(input) != 0 {
		tag, chunk, rest, err := dsmChunk(input)
		if err != nil {
			return nil, err
		}

		input = rest
		switch tag {
		case "SDFT":
			if !bytes.HasPrefix(chunk, []byte("MAINSONG")) {
				return nil, errInvalidModule
			}

			mainSong = true
		case "TITL":
			title = dsmText(chunk)
		case "SONG":
			var list psmPlaylist
			if err := list.read(chunk); err != nil {
				return nil, err
			}

			if len(list.orders) == 0 {
				continue
			}

			if len(playlists) >= 256 || len(playlists) != 0 && playlists[0].format != list.format {
				return nil, errInvalidModule
			}

			channels = max(channels, list.channels)
			playlists = append(playlists, list)
		case "PBOD":
			if len(patterns) >= int(index.NextPattern) {
				return nil, errInvalidModule
			}

			patterns = append(patterns, chunk)
		case "DSMP":
			if len(samples) >= 255 {
				return nil, errInvalidModule
			}

			samples = append(samples, chunk)
		}
	}

	selected := feature.SequenceIndex(features, 0)
	if !mainSong || selected < 0 || selected >= len(playlists) || len(patterns) == 0 {
		return nil, errInvalidModule
	}

	list := &playlists[selected]
	bank, err := list.format.samples(samples)
	if err != nil {
		return nil, err
	}

	decoded, err := list.format.patterns(patterns, playlists, channels, bank)
	if err != nil {
		return nil, err
	}

	orders := make([]byte, len(list.orders))
	for number, pattern := range list.orders {
		orders[number] = byte(pattern)
	}

	data, err := importedSong(orders, list.speed, list.bpm, channels, 0, psmSampleBank(bank), true, features)
	if err != nil {
		return nil, err
	}

	if title == "" {
		title = list.name
	}

	data.Name, data.Patterns = title, decoded
	data.RestartOrder = index.Order(list.restart)
	for number := range channels {
		data.ChannelSettings[number].InitialPanning = list.pan[number]
		data.ChannelSettings[number].InitialVolume = list.level[number]
	}

	return data, nil
}

func (format psmFormat) samples(chunks [][]byte) ([]s3mfile.SCRSFull, error) {
	const headerSize = 96
	bank := make([]s3mfile.SCRSFull, 255)
	word, long := binary.LittleEndian.Uint16, binary.LittleEndian.Uint32
	for _, chunk := range chunks {
		if len(chunk) < headerSize {
			return nil, io.ErrUnexpectedEOF
		}

		name, number, level, rate := chunk[13:46], 52, chunk[68], long(chunk[73:])
		if format == psmSinaria {
			name, number, level, rate = chunk[17:50], 56, chunk[73], uint32(word(chunk[78:]))
		}

		slot := int(word(chunk[number:]))
		if slot >= len(bank) || bank[slot].Ancillary != nil {
			return nil, errInvalidModule
		}

		length := long(chunk[number+2:])
		start, end := long(chunk[number+6:]), long(chunk[number+10:])
		if format == psmNew && end != 0 && end < length {
			end++
		}

		flags := uint16(dsmDelta)
		if chunk[0]&0x80 != 0 {
			flags |= dsmLoop
		}

		sample, err := dsmPCM(chunk[headerSize:], name, length, start, min(end, length), rate, (min(level, 127)+1)/2, flags)
		if err != nil {
			return nil, err
		}

		copy(sample.Head.Filename[:], chunk[1:9])
		bank[slot] = sample
	}

	return bank, nil
}

func (format psmFormat) patterns(chunks [][]byte, playlists []psmPlaylist, channels int, bank []s3mfile.SCRSFull) ([]song.Pattern, error) {
	const limit = int(index.NextPattern)
	patterns := make([]song.Pattern, limit)
	ids := make([]int, len(chunks))
	var used [limit]bool
	for number, chunk := range chunks {
		if len(chunk) < 10 || binary.LittleEndian.Uint32(chunk) != uint32(len(chunk)) {
			return nil, errInvalidModule
		}

		id, variant, body, err := psmID(chunk[4:])
		if err != nil || variant != format || id == limit || id == int(index.InvalidPattern) {
			return nil, errInvalidModule
		}

		ids[number], chunks[number] = id, body
		if id < limit {
			used[id] = true
		}
	}

	slots := make(map[int]int, len(chunks))
	var next, count int
	for number, input := range chunks {
		id := ids[number]
		if _, duplicate := slots[id]; duplicate || len(input) < 2 {
			return nil, errInvalidModule
		}

		slot := id
		if id >= limit {
			for used[next] {
				next++
			}

			slot, used[next] = next, true
		}

		slots[id] = slot
		count = max(count, slot+1)
		rows := int(binary.LittleEndian.Uint16(input))
		if rows < 1 || rows > 256 || len(input) < 2+2*rows {
			return nil, errInvalidModule
		}

		input = input[2:]
		pattern := importedPattern(rows, channels)
		for row := range rows {
			if len(input) < 2 {
				return nil, io.ErrUnexpectedEOF
			}

			size := int(binary.LittleEndian.Uint16(input))
			if size == 0 {
				input = input[2:]
				continue
			}

			if size < 2 || size > len(input) {
				return nil, errInvalidModule
			}

			if err := format.events(pattern[row:row+1], input[2:size]); err != nil {
				return nil, err
			}

			for _, cell := range pattern[row].(layout.Row) {
				if cell.Instrument != 0 && bank[cell.Instrument-1].Ancillary == nil {
					return nil, errInvalidModule
				}
			}

			input = input[size:]
		}

		patterns[slot] = pattern
	}

	for _, list := range playlists {
		for order, id := range list.orders {
			if id == limit || id == int(index.InvalidPattern) {
				continue
			}

			slot, ok := slots[id]
			if !ok {
				return nil, errInvalidModule
			}

			list.orders[order] = slot
		}
	}

	return patterns[:count], nil
}
