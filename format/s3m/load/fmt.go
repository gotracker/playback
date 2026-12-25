package load

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"slices"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

func FMTracker(reader io.Reader, features []feature.Feature) (song.Data, error) {
	const channels = 8
	var header struct {
		Signature                       [11]byte
		Tracker                         [20]byte
		Name                            [32]byte
		Channels                        [channels][19]byte
		LastRow, LastOrder, LastPattern byte
	}
	if err := binary.Read(reader, binary.LittleEndian, &header); err != nil {
		return nil, err
	}

	if string(header.Signature[:]) != "FMTracker\x01\x01" {
		return nil, errInvalidModule
	}

	samples := make([]s3mfile.SCRSFull, channels)
	for number, patch := range header.Channels {
		if patch[16]&0xfc != 0 || patch[17]&0xfc != 0 || patch[18]&0xf0 != 0 {
			return nil, errInvalidModule
		}

		adlib := &s3mfile.SCRSAdlibHeader{Volume: 64}
		adlib.C2Spd.Lo = 8215
		copy(adlib.SampleName[:], patch[:8])
		var registers [12]byte
		copy(registers[:], patch[8:])
		if _, err := binary.Decode(registers[:], binary.LittleEndian, &adlib.OPL2); err != nil {
			return nil, err
		}

		samples[number].Head.Type, samples[number].Ancillary = 2, adlib
	}

	orders := make([]byte, int(header.LastOrder)+1)
	delays := make([]byte, len(orders))
	mapping := make([]byte, int(header.LastPattern)+1)
	for _, buf := range [][]byte{orders, delays, mapping} {
		if _, err := io.ReadFull(reader, buf); err != nil {
			return nil, err
		}
	}

	for _, delay := range delays {
		if delay == 0 || delay > 8 {
			return nil, errInvalidModule
		}
	}

	data, err := importedSong(orders, int(delays[0]), 45, 0, channels, samples, false, features)
	if err != nil {
		return nil, err
	}

	data.Name = string(bytes.TrimRight(header.Name[:], "\x00 "))
	data.Timing.Fraction = song.TempoPrecision / 2
	for _, sample := range data.Instruments {
		sample.Inst.(*instrument.OPL2).ZeroHzStop = true
	}

	rows := int(header.LastRow) + 1
	input := bufio.NewReader(reader)
	var source [256]song.Pattern
	for _, number := range mapping {
		if source[number] != nil {
			return nil, errInvalidModule
		}

		pattern := importedPattern(rows, channels)
		for lane := range channels {
			for row := 0; row < rows; row++ {
				value, err := input.ReadByte()
				if err != nil {
					return nil, err
				}

				switch {
				case value&0x80 != 0:
					row += int(value & 0x7f)
				case value == 1:
					setNote(pattern[row].(layout.Row), lane, s3mfile.StopNote, 0)
				case value >= 2 && value <= 97:
					setNote(pattern[row].(layout.Row), lane, amfPitch(int(value)-1), byte(lane+1))
				}
			}
		}

		source[number] = pattern
	}

	variants := make(map[[2]byte]index.Pattern)
	for order, number := range orders {
		delay := delays[(order+1)%len(delays)]
		key := [2]byte{number, delay}
		if existing, ok := variants[key]; ok {
			data.OrderList[order] = existing
			continue
		}

		if len(data.Patterns) >= 254 {
			return nil, errInvalidModule
		}

		pattern := slices.Clone(source[number])
		if pattern == nil {
			pattern = importedPattern(rows, channels)
		}

		last := slices.Clone(pattern[rows-1].(layout.Row))
		setCommand(last, channels-1, 'A', delay)
		pattern[rows-1] = last
		data.OrderList[order] = index.Pattern(len(data.Patterns))
		variants[key] = data.OrderList[order]
		data.Patterns = append(data.Patterns, pattern)
	}

	return data, nil
}
