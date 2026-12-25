package load

import (
	"bytes"
	"encoding/binary"
	"io"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	s3mPeriod "github.com/gotracker/playback/format/s3m/period"
	"github.com/gotracker/playback/format/s3m/settings"
	"github.com/gotracker/playback/note"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	tcbMagic       = "AN COOL."
	tcbBetaMagic   = "AN COOL!"
	tcbChannels    = 4
	tcbRows        = 64
	tcbPatternSize = tcbRows * tcbChannels * 2
	tcbSlots       = 16
	tcbSampleBase  = 4 + tcbSlots*(4+8)
)

func TCB(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header struct {
		Magic           [8]byte
		Patterns        uint32
		Tempo, Reserved byte
		Orders          [128]byte
		Length, Padding byte
	}
	if err := binary.Read(reader, binary.BigEndian, &header); err != nil {
		return nil, err
	}

	magic := string(header.Magic[:])
	if magic != tcbMagic && magic != tcbBetaMagic || header.Patterns == 0 || header.Patterns > 128 {
		return nil, errInvalidModule
	}

	if header.Tempo > 15 || header.Reserved != 0 || header.Length > 127 || header.Padding != 0 {
		return nil, errInvalidModule
	}

	length := max(1, int(header.Length))
	for position, pattern := range header.Orders {
		if pattern >= 128 || position < length && uint32(pattern) >= header.Patterns {
			return nil, errInvalidModule
		}
	}

	var amiga uint16
	if magic == tcbMagic {
		if err := binary.Read(reader, binary.BigEndian, &amiga); err != nil {
			return nil, err
		}

		if amiga > 1 {
			return nil, errInvalidModule
		}
	}

	var names [tcbSlots][8]byte
	if err := binary.Read(reader, binary.BigEndian, &names); err != nil {
		return nil, err
	}

	var special [16]int16
	if magic == tcbMagic {
		if err := binary.Read(reader, binary.BigEndian, &special); err != nil {
			return nil, err
		}
	}

	events := make([]byte, header.Patterns*tcbPatternSize)
	if _, err := io.ReadFull(reader, events); err != nil {
		return nil, err
	}

	shift, rate := 0, s3mPeriod.DefaultC4SampleRate
	if amiga == 0 {
		shift, rate = 3, s3mPeriod.CalcFinetuneC4SampleRate(8+5)
	}

	samples, err := tcbSamples(reader, names, uint32(rate))
	if err != nil {
		return nil, err
	}

	data, err := importedSong(header.Orders[:length], 16-int(header.Tempo), 125, tcbChannels, 0, samples, false, features)
	if err != nil {
		return nil, err
	}

	data.Amiga = amiga != 0
	data.MS = settings.GetMachineSettings(true)
	shared := data.ChannelSettings[0].Memory.Shared
	shared.ModCompatibility, shared.AmigaLimits = true, true
	for lane := range data.ChannelSettings {
		pan := s3mfile.DefaultPanningLeft
		if lane == 1 || lane == 2 {
			pan = s3mfile.DefaultPanningRight
		}

		data.ChannelSettings[lane].InitialPanning = panning.Panning(pan.Value())
	}

	data.Patterns = make([]song.Pattern, header.Patterns)
	for number := range data.Patterns {
		pattern, err := tcbPattern(data, events[:tcbPatternSize], shift, special)
		if err != nil {
			return nil, err
		}

		data.Patterns[number] = pattern
		events = events[tcbPatternSize:]
	}

	return data, nil
}

func tcbPattern(data *layout.Song, events []byte, shift int, special [16]int16) (song.Pattern, error) {
	converter := data.MODPeriodConverter()
	pattern := importedPattern(tcbRows, tcbChannels)
	for _, target := range pattern {
		row := target.(layout.Row)
		for lane := range row {
			pitch, flags := events[0], events[1]
			events = events[2:]
			if pitch != 0 {
				if pitch < 0x10 || pitch > 0x3b {
					return nil, errInvalidModule
				}

				key := 24 + int(pitch>>4)*12 + int(pitch&15) + shift
				setNote(row, lane, amfPitch(key), (flags>>4)+1)
				row[lane].MODPeriod = uint16(converter.GetPeriod(note.Normal(key)) / 4)
			}

			switch effect := flags & 15; effect {
			case 0, 0x0e, 0x0f:
			case 0x0b:
				setCommand(row, lane, 'M', 0)
			case 0x0c:
				setCommand(row, lane, 'M', 64)
			case 0x0d:
				asylumEffect(row, lane, 0x0d, 0)
			default:
				value := int(special[effect])
				if value > 0 {
					asylumEffect(row, lane, 2, byte(min(255, (value+16)/32)))
				} else if value < 0 {
					asylumEffect(row, lane, 1, byte(min(255, (16-value)/32)))
				}
			}
		}
	}

	return pattern, nil
}

func tcbSamples(reader io.Reader, names [tcbSlots][8]byte, rate uint32) ([]s3mfile.SCRSFull, error) {
	bank, err := amfBody(reader)
	if err != nil {
		return nil, err
	}

	if len(bank) < tcbSampleBase {
		return nil, io.ErrUnexpectedEOF
	}

	samples := make([]s3mfile.SCRSFull, tcbSlots)
	remaining := uint32(amfMaxBytes)
	for slot, name := range names {
		settings := bank[4+slot*4:]
		location := bank[4+tcbSlots*4+slot*8:]
		offset := binary.BigEndian.Uint32(location)
		length := binary.BigEndian.Uint32(location[4:])
		var raw []byte
		if length > 1 {
			if offset < tcbSampleBase || length > remaining {
				return nil, errInvalidModule
			}

			if offset > uint32(len(bank)) || length > uint32(len(bank))-offset {
				return nil, io.ErrUnexpectedEOF
			}

			raw = bank[offset : offset+length : offset+length]
			remaining -= length
		}

		span := uint32(binary.BigEndian.Uint16(settings[2:]))
		var start, end uint32
		if span > 0 && span < length {
			start, end = length-span, length
		}

		volume := (min(settings[0], 127) + 1) / 2
		samples[slot] = amfPCM(raw, bytes.TrimRight(name[:], " \x00"), rate, volume, start, end, false)
	}

	return samples, nil
}
