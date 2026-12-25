package load

import (
	"bytes"
	"encoding/binary"
	"io"
	"strings"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	dsmiOldSlot     = 59
	dsmiNewSlot     = 65
	dsmiCompactSlot = 20
	dsmiMaxEvents   = 8 << 20
)

func DSMI(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var signature [4]byte
	if _, err := io.ReadFull(reader, signature[:]); err != nil {
		return nil, err
	}

	version := signature[3]
	compact := string(signature[:3]) == "DMF"
	var title [32]byte
	switch {
	case compact && version >= 10 && version <= 14:
	case string(signature[:3]) == "AMF" && (version == 1 || version >= 8 && version <= 14):
		if _, err := io.ReadFull(reader, title[:]); err != nil {
			return nil, err
		}
	default:
		return nil, errInvalidModule
	}

	var header [5]byte
	size := 4
	if version >= 9 {
		size++
	}

	if _, err := io.ReadFull(reader, header[:size]); err != nil {
		return nil, err
	}

	slots, count := int(header[0]), int(header[1])
	tracks := int(binary.LittleEndian.Uint16(header[2:]))
	channels := int(header[4])
	if version < 9 {
		channels = 4
	}

	if slots == 0 || count == 0 || count > int(index.NextPattern) || tracks == 0 || channels == 0 || channels > 32 || version < 12 && channels > 16 {
		return nil, errInvalidModule
	}

	body, err := amfBody(reader)
	if err != nil {
		return nil, err
	}

	buf := bytes.NewBuffer(body)
	var panCount int
	if version >= 12 {
		panCount = 32
	} else if version >= 9 {
		panCount = 16
	}

	pan := buf.Next(panCount)
	speed, bpm := 6, 125
	if version >= 13 {
		timing := buf.Next(2)
		if len(timing) != 2 {
			return nil, io.ErrUnexpectedEOF
		}

		if timing[0] >= 32 {
			bpm = int(timing[0])
		}

		speed = int(timing[1])
	}

	orders := make([]byte, count)
	patterns := make([]song.Pattern, count)
	assignments := make([][]byte, count)
	for number := range orders {
		orders[number] = byte(number)
		rows := 64
		if version >= 14 {
			length := buf.Next(2)
			if len(length) != 2 {
				return nil, io.ErrUnexpectedEOF
			}

			rows = int(binary.LittleEndian.Uint16(length))
			if rows == 0 || rows > 256 {
				return nil, errInvalidModule
			}
		}

		assignments[number] = buf.Next(2 * channels)
		if len(assignments[number]) != 2*channels {
			return nil, io.ErrUnexpectedEOF
		}

		patterns[number] = importedPattern(rows, channels)
	}

	width := dsmiNewSlot
	if compact {
		width = dsmiCompactSlot
	} else if version < 10 || version == 10 && dsmiShortHeaders(buf.Bytes(), slots) {
		width = dsmiOldSlot
	}

	samples, events, err := dsmiBank(buf.Bytes(), version, slots, tracks, width)
	if err != nil {
		return nil, err
	}

	remaining := dsmiMaxEvents
	for number, assignment := range assignments {
		for lane := range channels {
			track := int(binary.LittleEndian.Uint16(assignment[2*lane:]))
			if track > tracks {
				return nil, errInvalidModule
			}

			remaining -= len(events[track]) / 3
			if remaining < 0 {
				return nil, errInvalidModule
			}

			dsmiTrack(patterns[number], lane, events[track])
		}
	}

	data, err := importedSong(orders, speed, bpm, channels, 0, samples, false, features)
	if err != nil {
		return nil, err
	}

	data.Name = strings.TrimRight(string(title[:]), "\x00 ")
	data.Patterns = patterns
	for lane := range data.ChannelSettings {
		position := panning.FromMOD(byte(64 + 128*(lane%2)))
		if version >= 11 {
			position = panning.FromMOD(byte(min(255, max(0, 128+2*int(int8(pan[lane]))))))
			if pan[lane] == 100 {
				position = panning.Surround
			}
		}

		data.ChannelSettings[lane].InitialPanning = position
	}

	return data, nil
}

func dsmiShortHeaders(raw []byte, slots int) bool {
	if len(raw) < slots*dsmiNewSlot {
		return true
	}

	for number := range slots {
		header := raw[number*dsmiNewSlot:][:dsmiNewSlot]
		size := binary.LittleEndian.Uint32(header[50:])
		if header[0] > 1 || binary.LittleEndian.Uint32(header[46:]) > uint32(slots) || header[56] > 64 {
			return true
		}

		if binary.LittleEndian.Uint32(header[57:]) > size || binary.LittleEndian.Uint32(header[61:]) > size {
			return true
		}
	}

	return false
}

func dsmiBank(raw []byte, version byte, slots, tracks, width int) ([]s3mfile.SCRSFull, [][]byte, error) {
	buf := bytes.NewBuffer(raw)
	bank := buf.Next(width * slots)
	indices := buf.Next(2 * tracks)
	if len(indices) != 2*tracks {
		return nil, nil, io.ErrUnexpectedEOF
	}

	var highest int
	for number := range tracks {
		highest = max(highest, int(binary.LittleEndian.Uint16(indices[2*number:])))
	}

	if highest > buf.Len()/3 {
		return nil, nil, io.ErrUnexpectedEOF
	}

	physical := make([][]byte, highest+1)
	for number := 1; number <= highest; number++ {
		header := buf.Next(3)
		if len(header) != 3 {
			return nil, nil, io.ErrUnexpectedEOF
		}

		count := int(binary.LittleEndian.Uint16(header))
		if count > 0 && version == 1 {
			count++
		}

		physical[number] = buf.Next(count * 3)
		if len(physical[number]) != count*3 {
			return nil, nil, io.ErrUnexpectedEOF
		}
	}

	events := make([][]byte, tracks+1)
	for number := range tracks {
		events[number+1] = physical[binary.LittleEndian.Uint16(indices[2*number:])]
	}

	samples, err := dsmiSamples(buf, bank, version, slots, width)
	return samples, events, err
}

func dsmiSamples(buf *bytes.Buffer, bank []byte, version byte, slots, width int) ([]s3mfile.SCRSFull, error) {
	type slot struct {
		name, filename    []byte
		index, size, rate uint32
		start, end        uint32
		volume            byte
	}

	compact := width == dsmiCompactSlot
	entries := make([]slot, slots)
	sizes := make([]uint32, slots+1)
	remaining := uint32(amfMaxBytes)
	for number := range entries {
		header := bank[number*width:][:width]
		entry := &entries[number]
		var payload []byte
		if compact {
			entry.filename, payload = header[1:2], header[2:]
		} else {
			entry.name, entry.filename, payload = header[1:33], header[33:46], header[46:]
		}

		entry.index = binary.LittleEndian.Uint32(payload)
		if entry.index > uint32(slots) {
			return nil, errInvalidModule
		}

		if version < 10 {
			entry.size = uint32(binary.LittleEndian.Uint16(payload[4:]))
			entry.rate = uint32(binary.LittleEndian.Uint16(payload[6:]))
			entry.volume = payload[8]
			entry.start = uint32(binary.LittleEndian.Uint16(payload[9:]))
			entry.end = uint32(binary.LittleEndian.Uint16(payload[11:]))
			if entry.end == 0xffff {
				entry.end = 0
			}
		} else {
			entry.size = binary.LittleEndian.Uint32(payload[4:])
			entry.rate = uint32(binary.LittleEndian.Uint16(payload[8:]))
			entry.volume = payload[10]
			if width == dsmiOldSlot {
				entry.start = uint32(binary.LittleEndian.Uint16(payload[11:]))
				if entry.start > 0 {
					entry.end = entry.size
				}
			} else {
				entry.start = binary.LittleEndian.Uint32(payload[11:])
				if compact {
					entry.end = uint32(binary.LittleEndian.Uint16(payload[15:])) | uint32(payload[17])<<16
				} else {
					entry.end = binary.LittleEndian.Uint32(payload[15:])
				}
			}
		}

		if entry.index == 0 {
			entry.size = 0
		}

		if entry.size > remaining {
			return nil, errInvalidModule
		}

		remaining -= entry.size
		sizes[entry.index] = max(sizes[entry.index], entry.size)
		if header[0] == 0 || entry.end <= entry.start || entry.end-entry.start <= 2 {
			entry.end = 0
		}
	}

	waves := make([][]byte, slots+1)
	for number, size := range sizes {
		wave := buf.Next(int(size))
		if len(wave) != int(size) {
			return nil, io.ErrUnexpectedEOF
		}

		if compact {
			for pos := 1; pos < len(wave); pos++ {
				wave[pos] += wave[pos-1]
			}
		}

		waves[number] = wave
	}

	samples := make([]s3mfile.SCRSFull, slots)
	for number, entry := range entries {
		wave := waves[entry.index][:entry.size]
		samples[number] = amfPCM(wave, entry.name, entry.rate, entry.volume, entry.start, entry.end, false)
		copy(samples[number].Head.Filename[:], entry.filename)
	}

	return samples, nil
}

func dsmiTrack(pattern song.Pattern, lane int, events []byte) {
	for len(events) >= 3 {
		number, opcode, param := int(events[0]), events[1], events[2]
		events = events[3:]
		if number >= len(pattern) {
			break
		}

		row := pattern[number].(layout.Row)
		cell := &row[lane]
		switch {
		case opcode == 0 && param == 0:
			setNote(row, lane, 0xfe, cell.Instrument)
		case opcode < 0x7f:
			setNote(row, lane, amfPitch(int(opcode)-12), cell.Instrument)
			if param != 0xff {
				setVolume(row, lane, min(param, 64))
			}
		case opcode == 0x80:
			pitch := cell.Note
			if !cell.HasNote() {
				pitch = 0xff
			}

			setNote(row, lane, pitch, param+1)
		case opcode > 0x80:
			dsmiEffect(row, lane, opcode&0x7f, param)
		}
	}
}

func dsmiEffect(row layout.Row, lane int, opcode, param byte) {
	commands := [...]byte{0, 'A', 'D', 0, 'E', 0, 'G', 'I', 'J', 'H', 'L', 'K', 'C', 'B', 0, 'Q', 'O', 'D', 'E', 'S', 'S', 'T', 'E', 'X'}
	if int(opcode) >= len(commands) {
		return
	}

	command := commands[opcode]
	switch opcode {
	case 2, 10, 11, 17:
		if opcode == 17 && param == 0 {
			return
		}

		if param >= 128 {
			param = -param & 15
			if opcode == 17 {
				param |= 0xf0
			}
		} else {
			param <<= 4
			if opcode == 17 {
				param |= 15
			}
		}
	case 3:
		setVolume(row, lane, min(param, 64))
		return
	case 4, 18, 22:
		if opcode != 4 && param == 0 {
			return
		}

		if param >= 128 {
			command, param = 'F', -param&127
		}

		if opcode == 18 {
			param = 0xf0 | param&15
		} else if opcode == 22 {
			param = 0xe0 | param&15
		}
	case 12:
		param = param/10<<4 | param%10
	case 19:
		param = 0xd0 | param&15
	case 20:
		param = 0xc0 | param&15
	case 23:
		if param == 100 {
			param = 0xa4
		} else {
			param = byte(min(128, max(0, int(int8(param))+64)))
			if row[lane].HasCommand() {
				if !row[lane].HasVolume() {
					setVolume(row, lane, 128+param/2)
				}

				return
			}
		}
	}

	if command != 0 {
		setCommand(row, lane, command, param)
	}
}
