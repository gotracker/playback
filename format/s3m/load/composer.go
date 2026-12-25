package load

import (
	"bytes"
	"encoding/binary"
	"io"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

func composerPatch(name, patch []byte) s3mfile.SCRSFull {
	var sample s3mfile.SCRSFull
	header := &s3mfile.SCRSAdlibHeader{Volume: 64}
	copy(header.SampleName[:], bytes.TrimRight(name, " \x00"))
	header.OPL2 = s3mfile.OPL2Specs{
		Modulat0: patch[1], Carrier0: patch[6],
		Modulat1: patch[2], Carrier1: patch[7],
		Modulat2: patch[3], Carrier2: patch[8],
		Modulat3: patch[4], Carrier3: patch[9],
		Modulat4: patch[5], Carrier4: patch[10], Global: patch[0],
	}
	sample.Head.Type, sample.Ancillary = 2, header
	return sample
}

func Composer667(reader io.Reader, features []feature.Feature) (song.Data, error) {
	const (
		channels        = 18
		rows            = 32
		maxPatternBytes = 4674
	)
	var header struct {
		Signature     [2]byte
		Names         [64][8]byte
		Speed, Orders byte
		Offsets       [128]uint16
	}
	if err := binary.Read(reader, binary.LittleEndian, &header); err != nil {
		return nil, err
	}

	if string(header.Signature[:]) != "gf" || header.Speed < 1 || header.Speed > 15 || header.Orders == 0 || header.Orders > 128 {
		return nil, errInvalidModule
	}

	for number, offset := range header.Offsets {
		if number > 0 && offset <= header.Offsets[number-1] {
			return nil, errInvalidModule
		}
	}

	orders := make([]byte, header.Orders)
	if _, err := io.ReadFull(reader, orders); err != nil {
		return nil, err
	}

	samples := make([]s3mfile.SCRSFull, len(header.Names))
	for slot, name := range header.Names {
		for _, value := range name {
			if value < 32 {
				return nil, errInvalidModule
			}
		}

		var patch [11]byte
		if _, err := io.ReadFull(reader, patch[:]); err != nil {
			return nil, err
		}

		samples[slot] = composerPatch(name[:], patch[:])
	}

	payload, err := io.ReadAll(io.LimitReader(reader, 1<<16+maxPatternBytes))
	if err != nil {
		return nil, err
	}

	data, err := importedSong(orders, int(header.Speed), 150, 0, channels, samples, false, features)
	if err != nil {
		return nil, err
	}

	data.Patterns = make([]song.Pattern, len(header.Offsets))
	var sides [2]bool
	for _, number := range orders {
		if int(number) >= len(header.Offsets) {
			return nil, errInvalidModule
		}

		if data.Patterns[number] != nil {
			continue
		}

		start := int(header.Offsets[number])
		end := min(len(payload), start+maxPatternBytes)
		if int(number)+1 < len(header.Offsets) {
			end = min(end, int(header.Offsets[number+1]))
		}

		if start >= end {
			return nil, io.ErrUnexpectedEOF
		}

		pattern := importedPattern(rows, channels)
		data.Patterns[number] = pattern
		input := payload[start:end]
		for row := 0; row < rows; {
			if len(input) == 0 {
				return nil, io.ErrUnexpectedEOF
			}

			command := input[0]
			input = input[1:]
			cells := pattern[row].(layout.Row)
			if command == 0xfb {
				setCommand(cells, 0, 'C', 0)
				continue
			}

			if len(input) == 0 {
				return nil, io.ErrUnexpectedEOF
			}

			value := input[0]
			input = input[1:]
			switch command {
			case 0xff:
				if value == 0 {
					row = rows
				} else {
					row += int(value)
				}
			case 0xfc:
				setCommand(cells, 0, 'B', value)
			case 0xfd, 0xfe:
				if value >= channels || len(input) == 0 || input[0] > 63 {
					return nil, errInvalidModule
				}

				if command == 0xfd {
					setVolume(cells, int(value), 63-input[0])
				} else {
					pitch := s3mfile.Note(s3mfile.EmptyNote)
					if cells[value].HasNote() {
						pitch = cells[value].Note
					}

					setNote(cells, int(value), pitch, input[0]+1)
				}

				input = input[1:]
			default:
				if command >= channels || value >= 0x7c || value&15 >= 12 {
					return nil, errInvalidModule
				}

				sides[command%2] = true
				setNote(cells, int(command), s3mfile.Note(value), cells[command].Instrument)
			}
		}
	}

	if sides[0] && sides[1] {
		for number := range data.ChannelSettings {
			data.ChannelSettings[number].InitialPanning = panning.Panning(number%2) * panning.MaxPanning
		}
	}

	return data, nil
}
