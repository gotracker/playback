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
	farChannels = 16
	farRowBytes = farChannels * 4
	farBPM      = 80
)

func FAR(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [98]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	if string(header[:4]) != "FAR\xfe" || string(header[44:47]) != "\r\n\x1a" {
		return nil, errInvalidModule
	}

	orderOffset := int(binary.LittleEndian.Uint16(header[96:]))
	patternOffset := int(binary.LittleEndian.Uint16(header[47:])) - len(header)
	if patternOffset < orderOffset+771 {
		return nil, errInvalidModule
	}

	body, err := amfBody(reader)
	if err != nil {
		return nil, err
	}

	if len(body) < patternOffset {
		return nil, io.ErrUnexpectedEOF
	}

	directory := body[orderOffset:patternOffset]
	orders := directory[:directory[257]]
	buf := bytes.NewBuffer(body[patternOffset:])
	var patterns []song.Pattern
	for number := range 256 {
		size := int(binary.LittleEndian.Uint16(directory[259+number*2:]))
		if size == 0 {
			continue
		}

		if size < 2+farRowBytes || size > 2+256*farRowBytes || (size-2)%farRowBytes != 0 || size > buf.Len() {
			return nil, errInvalidModule
		}

		for len(patterns) < number {
			patterns = append(patterns, nil)
		}

		patterns = append(patterns, farPattern(buf.Next(size)))
	}

	if len(orders) == 0 || len(patterns) == 0 {
		return nil, errInvalidModule
	}

	for _, order := range orders {
		if order < byte(index.NextPattern) && (int(order) >= len(patterns) || patterns[order] == nil) {
			return nil, errInvalidModule
		}
	}

	samples, err := farSamples(buf)
	if err != nil {
		return nil, err
	}

	data, err := importedSong(orders, int(header[75]), farBPM, farChannels, 0, samples, true, features)
	if err != nil {
		return nil, err
	}

	data.Name = string(bytes.TrimRight(header[4:44], "\x00 "))
	data.Patterns = patterns
	if int(directory[258]) < len(orders) {
		data.RestartOrder = index.Order(directory[258])
	}

	for lane := range data.ChannelSettings {
		setting := &data.ChannelSettings[lane]
		setting.Muted = header[50+lane] == 0
		setting.InitialPanning = panning.FromMOD((header[76+lane]&15)*16 + 8)
	}

	return data, nil
}

func farPattern(raw []byte) song.Pattern {
	pattern := importedPattern((len(raw)-2)/farRowBytes, farChannels)
	breakRow := int(raw[0])
	pending := breakRow > 0 && breakRow < len(pattern)-2
	raw = raw[2:]
	for number, target := range pattern {
		row := target.(layout.Row)
		for lane := range row {
			pitch, slot, level, effect := raw[0], raw[1], raw[2], raw[3]
			raw = raw[4:]
			if pitch > 0 && pitch <= 72 && slot < 64 {
				setNote(row, lane, amfPitch(int(pitch)+23), slot+1)
			}

			if level > 0 && level <= 16 {
				setVolume(row, lane, byte((int(level)-1)*64/15))
			}

			if effect != 0 {
				farEffect(row, lane, effect)
			}
		}

		if pending && number > breakRow {
			for lane := range row {
				if row[lane].Command == 0 {
					setCommand(row, lane, 'C', 0)
					pending = false
					break
				}
			}
		}
	}

	return pattern
}

func farEffect(row layout.Row, lane int, effect byte) {
	code, param := effect>>4, effect&15
	commands := [...]byte{0, 'F', 'E', 'G', 'Q', 'H', 'H', 'D', 'D', 'H', 0, 'S', 'S', 0, 0, 'A'}
	switch code {
	case 1, 2:
		param |= 0xf0
	case 3:
		if param != 0 {
			param = 60 / param
		}
	case 4:
		param = 6/(1+param) + 1
	case 6, 7:
		param *= 8
	case 10:
		setVolume(row, lane, (param+1)*4)
	case 11:
		param |= 0x80
	case 12:
		param = 0xd0 | (6/(1+param) + 1)
	}

	if command := commands[code]; command != 0 {
		setCommand(row, lane, command, param)
	}
}

func farSamples(buf *bytes.Buffer) ([]s3mfile.SCRSFull, error) {
	var presence [8]byte
	if _, err := io.ReadFull(buf, presence[:]); err != nil {
		return nil, err
	}

	var samples []s3mfile.SCRSFull
	for slot := range 64 {
		if presence[slot/8]&(1<<(slot%8)) == 0 {
			continue
		}

		header := buf.Next(48)
		if len(header) != 48 {
			return nil, io.ErrUnexpectedEOF
		}

		size := binary.LittleEndian.Uint32(header[32:])
		wide := header[46]&1 != 0
		if size > uint32(buf.Len()) || wide && size%2 != 0 {
			return nil, errInvalidModule
		}

		var start, end uint32
		if header[47]&8 != 0 {
			start = binary.LittleEndian.Uint32(header[38:])
			end = binary.LittleEndian.Uint32(header[42:])
			if wide {
				start /= 2
				end /= 2
			}
		}

		for len(samples) < slot {
			samples = append(samples, amfPCM(nil, nil, 8363*2, 0, 0, 0, false))
		}

		level := min(header[37], 16) * 4
		samples = append(samples, amfPCM(buf.Next(int(size)), header[:32], 8363*2, level, start, end, wide))
	}

	return samples, nil
}
