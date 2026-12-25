package load

import (
	"bytes"
	"encoding/binary"
	"io"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	musNameSize   = 32
	musRefSize    = musNameSize + 2
	musSettings   = musNameSize + 31*musRefSize
	musHeaderSize = musSettings + 14
	musChunkSize  = 8
	musMaxSong    = 0x40000
	musChannels   = 4
	musSampleSize = musNameSize + 8
	musRows       = 64
)

func KarlMorton(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var first [musChunkSize]byte
	if _, err := io.ReadFull(reader, first[:]); err != nil {
		return nil, err
	}

	if string(first[:4]) != "SONG" || binary.LittleEndian.Uint32(first[4:]) > musMaxSong {
		return nil, errInvalidModule
	}

	input, err := amfBody(io.MultiReader(bytes.NewReader(first[:]), reader))
	if err != nil {
		return nil, err
	}

	var songs, samples [][]byte
	for len(input) != 0 {
		if len(input) < musChunkSize {
			return nil, io.ErrUnexpectedEOF
		}

		size := binary.LittleEndian.Uint32(input[4:])
		if size < musChunkSize || size > uint32(len(input)) {
			return nil, errInvalidModule
		}

		chunk := input[musChunkSize:size]
		switch string(input[:4]) {
		case "SONG":
			if len(songs) >= 256 || !musValidSong(chunk) {
				return nil, errInvalidModule
			}

			songs = append(songs, chunk)
		case "SMPL":
			if len(samples) >= 255 || len(chunk) < musSampleSize || !musValidName(chunk[:musNameSize]) {
				return nil, errInvalidModule
			}

			length := binary.LittleEndian.Uint32(chunk[36:])
			if length > uint32(len(chunk)-musSampleSize) {
				return nil, io.ErrUnexpectedEOF
			}

			samples = append(samples, chunk[:musSampleSize+length])
		}

		input = input[size:]
	}

	selected := feature.SequenceIndex(features, 0)
	if selected < 0 || selected >= len(songs) || len(samples) == 0 {
		return nil, errInvalidModule
	}

	bank, mapping, err := musBank(songs, samples, selected)
	if err != nil {
		return nil, err
	}

	chunk := songs[selected]
	patterns, restart, err := musPatterns(chunk, mapping)
	if err != nil {
		return nil, err
	}

	orders := make([]byte, len(patterns))
	for number := range orders {
		orders[number] = byte(number)
	}

	data, err := importedSong(orders, 6, 125, musChannels, 0, bank, true, features)
	if err != nil {
		return nil, err
	}

	data.Name = string(bytes.TrimRight(chunk[:musNameSize], "\x00"))
	data.Patterns, data.RestartOrder, data.Amiga = patterns, restart, true
	data.ChannelSettings[0].Memory.Shared.ModCompatibility = true
	for lane := range data.ChannelSettings {
		data.ChannelSettings[lane].InitialPanning = panning.FromMOD([4]byte{64, 192, 192, 64}[lane])
	}

	return data, nil
}

func musMODRate(fine byte) uint32 {
	return [...]uint32{
		8363, 8413, 8463, 8529, 8581, 8651, 8723, 8757,
		7895, 7941, 7985, 8046, 8107, 8169, 8232, 8280,
	}[fine&15]
}

func musBank(songs, samples [][]byte, selected int) ([]s3mfile.SCRSFull, [32]byte, error) {
	var mapping [32]byte
	bank := make([]s3mfile.SCRSFull, len(samples))
	byName := make(map[string]int, len(samples))
	for slot, sample := range samples {
		name := string(sample[:musNameSize])
		if _, exists := byName[name]; !exists {
			byName[name] = slot
		}
	}

	variants := make(map[string]byte)
	budget := amfMaxBytes
	for number, chunk := range songs {
		for slot := 1; slot < len(mapping); slot++ {
			ref := chunk[musNameSize+(slot-1)*musRefSize:][:musRefSize]
			source, found := byName[string(ref[:musNameSize])]
			if ref[0] == 0 || !found {
				continue
			}

			id := variants[string(ref)]
			if id == 0 {
				sample := samples[source]
				if bank[source].Ancillary != nil {
					if len(bank) == 255 {
						return nil, mapping, errInvalidModule
					}

					source = len(bank)
					bank = append(bank, s3mfile.SCRSFull{})
				}

				pcm := sample[musSampleSize:]
				budget -= len(pcm)
				if budget < 0 {
					return nil, mapping, errInvalidModule
				}

				start := binary.LittleEndian.Uint32(sample[32:])
				bank[source] = amfPCM(pcm, sample[:musNameSize], musMODRate(ref[32]), ref[33], start, uint32(len(pcm)), false)
				id = byte(source + 1)
				variants[string(ref)] = id
			}

			if number == selected {
				mapping[slot] = id
			}
		}
	}

	for slot, sample := range samples {
		if bank[slot].Ancillary != nil {
			continue
		}

		pcm := sample[musSampleSize:]
		budget -= len(pcm)
		if budget < 0 {
			return nil, mapping, errInvalidModule
		}

		start := binary.LittleEndian.Uint32(sample[32:])
		bank[slot] = amfPCM(pcm, sample[:musNameSize], musMODRate(0), 64, start, uint32(len(pcm)), false)
	}

	return bank, mapping, nil
}

func musPatterns(chunk []byte, mapping [32]byte) ([]song.Pattern, index.Order, error) {
	music := chunk[musHeaderSize:]
	channels := int(chunk[musSettings+2])
	restart := binary.LittleEndian.Uint32(chunk[musSettings+6:])
	var previous [musChannels][4]byte
	for lane := range previous {
		previous[lane][2] = 0xff
	}

	var repeats [musChannels]byte
	var patterns []song.Pattern
	var restartOrder index.Order
	var restartRow, cursor, rows int
	for cursor < len(music) || repeats != [musChannels]byte{} {
		rowNumber := rows % musRows
		if rowNumber == 0 {
			if len(patterns) >= int(index.NextPattern) {
				return nil, 0, errInvalidModule
			}

			patterns = append(patterns, importedPattern(musRows, musChannels))
		}

		row := patterns[len(patterns)-1][rowNumber].(layout.Row)
		for lane := range channels {
			cell := &previous[lane]
			switch {
			case repeats[lane] != 0:
				repeats[lane]--
			case cursor == len(music):
				continue
			default:
				if uint32(cursor) == restart {
					restartOrder, restartRow = index.Order(len(patterns)-1), rowNumber
				}

				pitch := music[cursor]
				cursor++
				if pitch&0x80 != 0 {
					repeats[lane] = pitch & 127
				} else {
					if cursor == len(music) {
						return nil, 0, io.ErrUnexpectedEOF
					}

					instrument := music[cursor]
					cursor++
					cell[0], cell[1] = pitch, mapping[instrument&31]
					if instrument&0x80 == 0 {
						if len(music)-cursor < 2 {
							return nil, 0, io.ErrUnexpectedEOF
						}

						cell[2], cell[3] = music[cursor], music[cursor+1]
						cursor += 2
					}
				}
			}

			if cell[0] > 0 && cell[0] <= 36 || cell[1] != 0 {
				pitch := s3mfile.EmptyNote
				if cell[0] > 0 && cell[0] <= 36 {
					pitch = amfPitch(int(cell[0]) + 35)
					row[lane].MODPeriod = packedMODPeriods[cell[0]]
				}

				setNote(row, lane, pitch, cell[1])
			}

			musEffect(row, lane, cell[2], cell[3])
		}

		rows++
	}

	last := patterns[len(patterns)-1]
	if end := (rows - 1) % musRows; end != musRows-1 || restartRow != 0 {
		for number := end; number < musRows; number++ {
			row := last[number].(layout.Row)
			for lane := range row {
				if !row[lane].HasCommand() {
					setCommand(row, lane, 'C', byte(restartRow/10*16+restartRow%10))
					return patterns, restartOrder, nil
				}
			}
		}
	}

	return patterns, restartOrder, nil
}

func musEffect(row layout.Row, lane int, command, param byte) {
	effects := [...]byte{12, 14, 14, 14, 14, 14, 9, 3, 5, 4, 6, 0, 1, 2, 10, 14, 3, 14, 15, 7}
	if int(command) >= len(effects) {
		return
	}

	switch command {
	case 1, 2, 3, 4, 5, 15, 17:
		mask := [18]byte{1: 0xa0, 2: 0xb0, 3: 0x10, 4: 0x20, 5: 0x50, 15: 0x90, 17: 0xc0}
		param = mask[command] | param&15
	case 16:
		param = 0xff
	}

	asylumEffect(row, lane, effects[command], param)
}
func musValidName(field []byte) bool {
	end := bytes.IndexByte(field, 0)
	if end < 0 {
		return false
	}

	for offset, value := range field {
		if offset < end && value < 32 || offset > end && value != 0 {
			return false
		}
	}

	return true
}

func musValidSong(chunk []byte) bool {
	if len(chunk) <= musHeaderSize || len(chunk) > musMaxSong-musChunkSize || !musValidName(chunk[:musNameSize]) {
		return false
	}

	settings := chunk[musSettings:]
	channels := binary.LittleEndian.Uint32(settings[2:])
	if binary.LittleEndian.Uint16(settings) != 0 || channels == 0 || channels > musChannels || binary.LittleEndian.Uint32(settings[10:]) != uint32(len(chunk)-musHeaderSize) {
		return false
	}

	for offset := musNameSize; offset < musSettings; offset += musRefSize {
		ref := chunk[offset:][:musRefSize]
		if !musValidName(ref[:musNameSize]) || ref[32] > 15 || ref[33] > 64 {
			return false
		}
	}

	return true
}
