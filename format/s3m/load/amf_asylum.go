package load

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	asylumMagic    = "ASYLUM Music Format V1.0\x00"
	asylumSlots    = 64
	asylumSlotSize = 37
	asylumChannels = 8
	asylumRows     = 64
	asylumCellSize = 4
)

func Asylum(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [38]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	slots, count, length := int(header[34]), int(header[35]), int(header[36])
	if string(header[:len(asylumMagic)]) != asylumMagic || slots > asylumSlots || count == 0 || length == 0 {
		return nil, errInvalidModule
	}

	body, err := amfBody(reader)
	if err != nil {
		return nil, err
	}

	buf := bytes.NewBuffer(body)
	orders := buf.Next(256)
	bank := buf.Next(asylumSlots * asylumSlotSize)
	if len(bank) != asylumSlots*asylumSlotSize {
		return nil, io.ErrUnexpectedEOF
	}

	for _, order := range orders[:length] {
		if int(order) >= count || order >= byte(index.NextPattern) {
			return nil, errInvalidModule
		}
	}

	patterns := make([]song.Pattern, count)
	for number := range patterns {
		patterns[number], err = asylumPattern(buf)
		if err != nil {
			return nil, err
		}
	}

	samples := make([]s3mfile.SCRSFull, slots)
	for number := range samples {
		slot := bank[number*asylumSlotSize:][:asylumSlotSize]
		size := binary.LittleEndian.Uint32(slot[25:])
		if size > uint32(buf.Len()) {
			return nil, io.ErrUnexpectedEOF
		}

		start := binary.LittleEndian.Uint32(slot[29:])
		span := binary.LittleEndian.Uint32(slot[33:])
		if span <= 2 || span > size || start > size-span {
			span = 0
		}

		fine := int8(slot[22]<<4) >> 4
		tone := float64(int8(slot[24])) + float64(fine)/8
		rate := uint32(math.Round(8363 * math.Exp2(tone/12)))
		samples[number] = amfPCM(buf.Next(int(size)), slot[:22], rate, slot[23], start, start+span, false)
	}

	data, err := importedSong(orders[:length], int(header[32]), int(header[33]), asylumChannels, 0, samples, true, features)
	if err != nil {
		return nil, err
	}

	data.Patterns = patterns
	if header[37] < header[36] {
		data.RestartOrder = index.Order(header[37])
	}

	for lane := range data.ChannelSettings {
		data.ChannelSettings[lane].InitialPanning = panning.FromMOD([4]byte{64, 192, 192, 64}[lane%4])
	}

	data.ChannelSettings[0].Memory.Shared.ModCompatibility = true
	return data, nil
}

func asylumPattern(reader io.Reader) (song.Pattern, error) {
	var raw [asylumRows * asylumChannels * asylumCellSize]byte
	if _, err := io.ReadFull(reader, raw[:]); err != nil {
		return nil, err
	}

	pattern := importedPattern(asylumRows, asylumChannels)
	for number, target := range pattern {
		row := target.(layout.Row)
		for lane := range row {
			offset := (number*asylumChannels + lane) * asylumCellSize
			event := raw[offset : offset+asylumCellSize]
			if event[0] != 0 || event[1] != 0 {
				pitch := s3mfile.Note(0xff)
				if event[0] != 0 {
					pitch = amfPitch(int(event[0]))
				}

				setNote(row, lane, pitch, event[1])
			}

			if event[2] != 0 || event[3] != 0 {
				asylumEffect(row, lane, event[2], event[3])
			}
		}
	}

	return pattern, nil
}

func asylumEffect(row layout.Row, lane int, effect, param byte) {
	commands := [...]byte{'J', 'F', 'E', 'G', 'H', 'L', 'K', 'R', 'X', 'O', 'D', 'B', 0, 'C', 'S', 'A'}
	if int(effect) >= len(commands) {
		return
	}

	row[lane].MODEffect = uint16(effect)<<8 | uint16(param)
	command := commands[effect]
	switch effect {
	case 0x0c:
		setVolume(row, lane, min(param, 64))
		return
	case 0x0e:
		switch param >> 4 {
		case 1, 2, 10, 11:
			command = '@' + channel.MODFineSlideCommand
		case 5:
			param = 0x20 | (param&15 ^ 8)
		case 9:
			command, param = '@'+channel.MODRetriggerCommand, param&15
		default:
			extended := [16]byte{3: 1, 4: 3, 6: 11, 7: 4, 8: 8, 12: 12, 13: 13, 14: 14, 15: 15}
			param = extended[param>>4]<<4 | param&15
		}
	case 0x0f:
		if param >= 32 {
			command = 'T'
		}
	}

	setCommand(row, lane, command, param)
}
