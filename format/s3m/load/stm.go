package load

import (
	"bytes"
	"encoding/binary"
	"io"
	"strings"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	stmHeaderSize    = 48
	stmSamples       = 31
	stmSampleSize    = 32
	stmOrdersOffset  = stmHeaderSize + stmSamples*stmSampleSize
	stmChannels      = 4
	stmRows          = 64
	stmMaxPatterns   = 64
	stmMaxBytes      = 1<<20 + 1<<16
	stmPackedVersion = 21
	stmDefaultTiming = 0x60
)

func LooksLikeSTM(header []byte) bool {
	if len(header) < stmHeaderSize || header[28] != 0x1a && header[28] != 2 || header[29] != 2 || header[30] != 2 {
		return false
	}

	switch header[31] {
	case 0, 10, 20, stmPackedVersion:
	default:
		return false
	}

	return header[33] > 0 && header[33] <= stmMaxPatterns && stmHeaderValid(header[20:28], header[34])
}

func stmHeaderValid(tracker []byte, level byte) bool {
	for _, value := range tracker {
		if value < 0x20 || value > 0x7e {
			return false
		}
	}

	return level <= 64 || level == 0x58
}

func STM(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [stmHeaderSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	if !LooksLikeSTM(header[:]) {
		return nil, errInvalidModule
	}

	version, count, level := header[31], int(header[33]), header[34]
	orderSize := 128
	if version == 0 {
		orderSize = 64
	}

	if version <= 10 {
		level = 64
	}

	body, err := io.ReadAll(io.LimitReader(reader, stmMaxBytes-stmHeaderSize+1))
	if err != nil {
		return nil, err
	}

	if len(body) > stmMaxBytes-stmHeaderSize {
		return nil, errInvalidModule
	}

	const bankSize = stmOrdersOffset - stmHeaderSize
	if len(body) < bankSize+orderSize+count*stmRows*stmChannels {
		return nil, io.ErrUnexpectedEOF
	}

	orders, err := stmOrders(body[bankSize:bankSize+orderSize], count)
	if err != nil {
		return nil, err
	}

	stream := bytes.NewBuffer(body[bankSize+orderSize:])
	patterns := make([]song.Pattern, count)
	for number := range patterns {
		patterns[number], err = stmPattern(stream, version)
		if err != nil {
			return nil, err
		}
	}

	samples := make([]s3mfile.SCRSFull, stmSamples)
	for number := range samples {
		slot := body[number*stmSampleSize:][:stmSampleSize]
		if slot[12] != 0 && slot[12] != '.' {
			return nil, errInvalidModule
		}

		word := binary.LittleEndian.Uint16
		offset := int(word(slot[14:]))*16 - stmHeaderSize
		length := int(word(slot[16:]))
		start, end := int(word(slot[18:])), int(word(slot[20:]))
		var pcm []byte
		if length >= 2 && slot[22] != 0 {
			if start < length && end > start && end != 0xffff {
				length = max(length, end)
			} else {
				end = 0
			}

			if offset < len(body)-stream.Len() || offset > len(body)-length {
				return nil, errInvalidModule
			}

			pcm = body[offset : offset+length]
		}

		samples[number] = amfPCM(pcm, slot[:12], uint32(word(slot[24:])), slot[22], uint32(start), uint32(end), false)
	}

	return stmSong(header[:20], orders, header[32], version, level, patterns, samples, features)
}

func stmOrders(raw []byte, patterns int) ([]byte, error) {
	for position, order := range raw {
		if order == 99 || order == 0xff {
			raw = raw[:position]
			break
		}

		if int(order) >= patterns {
			return nil, errInvalidModule
		}
	}

	if len(raw) == 0 {
		return nil, errInvalidModule
	}

	return raw, nil
}

func stmSong(name, orders []byte, timing, version, level byte, patterns []song.Pattern, samples []s3mfile.SCRSFull, features []feature.Feature) (song.Data, error) {
	speed, tempo := stmClock(timing, version)
	bpm := tempo / song.TempoPrecision
	data, err := importedSong(orders, speed, bpm, stmChannels, 0, samples, true, features)
	if err != nil {
		return nil, err
	}

	name, _, _ = bytes.Cut(name, []byte{0})
	data.Name = strings.TrimSpace(string(name))
	data.GlobalVolume = volume.Volume(min(level, 64))
	data.InitialBPM = bpm
	data.Timing.Fraction = tempo % song.TempoPrecision
	data.Patterns = patterns
	data.ChannelSettings[0].Memory.Shared.ST2Vibrato = true
	return data, nil
}

func stmClock(value, version byte) (int, int) {
	const mixingRate = 23863
	factors := [...]int{140, 50, 25, 15, 10, 7, 6, 4, 3, 3, 2, 2, 2, 2, 1, 1}
	if version < stmPackedVersion {
		value = value/10<<4 | value%10
	}

	if value == 0 {
		value = stmDefaultTiming
	}

	speed := int(value >> 4)
	tickRate := 50 - factors[speed]*int(value&15)/16
	frames := mixingRate / tickRate
	if frames < 0 {
		frames += 1 << 16
	}

	tempo := (mixingRate*5*song.TempoPrecision + frames) / (2 * frames)
	return max(speed, 1), max(tempo, song.TempoPrecision)
}

func stmTiming(value, version byte) (int, int) {
	speed, tempo := stmClock(value, version)
	return speed, (tempo + song.TempoPrecision/2) / song.TempoPrecision
}

func stmPattern(stream *bytes.Buffer, version byte) (song.Pattern, error) {
	pattern := importedPattern(stmRows, stmChannels)
	for _, target := range pattern {
		row := target.(layout.Row)
		for lane := range row {
			pitch, err := stream.ReadByte()
			if err != nil {
				return nil, io.ErrUnexpectedEOF
			}

			switch pitch {
			case 0xfb:
				setNote(row, lane, 0x20, 0)
				setVolume(row, lane, 0)
				continue
			case 0xfc:
				continue
			case 0xfd:
				setNote(row, lane, s3mfile.StopNote, 0)
				continue
			}

			fields := stream.Next(3)
			if len(fields) != 3 {
				return nil, io.ErrUnexpectedEOF
			}

			if pitch >= 0x60 && pitch != 0xfe {
				pitch = 0xff
			}

			stmNote(row, lane, pitch, fields[0]>>3)
			if level := fields[0]&7 | (fields[1]&0xf0)>>1; level <= 64 {
				setVolume(row, lane, level)
			}

			stmCommand(row, lane, fields[1], fields[2])
		}
	}

	stmEffects(pattern, version)
	return pattern, nil
}

func stmNote(row layout.Row, lane int, pitch, instrument byte) {
	note := s3mfile.EmptyNote
	switch {
	case pitch < 0xf0:
		note = amfPitch(min(107, 24+12*int(pitch>>4)+int(pitch&15)))
	case pitch == 0xfe:
		note = s3mfile.StopNote
	}

	if note != s3mfile.EmptyNote || instrument != 0 {
		setNote(row, lane, note, instrument)
	}
}

func stmCommand(row layout.Row, lane int, command, param byte) {
	command = '@' + command&15
	if command < 'A' || command > 'J' || param == 0 && command != 'B' && command != 'C' && command != 'I' {
		return
	}

	if command == 'D' && param&15 != 0 {
		param &= 15
	}

	setCommand(row, lane, command, param)
}

func stmEffects(pattern song.Pattern, version byte) {
	jump := -1
	for number, target := range pattern {
		row := target.(layout.Row)
		var bpm int
		breakLane := -1
		for lane := range row {
			cell := &row[lane]
			switch cell.Command + '@' {
			case 'A':
				speed, tempo := stmTiming(byte(cell.Info), version)
				cell.Info, bpm = channel.DataEffect(speed), tempo
			case 'B':
				jump = int(cell.Info)
				cell.What &^= 0x80
				cell.Command, cell.Info = 0, 0
			case 'C':
				breakLane = lane
			}
		}

		if jump >= 0 && (breakLane >= 0 || number == len(pattern)-1) {
			if breakLane >= 0 && row[breakLane].Info == 0 {
				setCommand(row, breakLane, 'B', byte(jump))
			} else {
				stmExtraCommand(&pattern[number], 'B', byte(jump))
			}

			jump = -1
		}

		if bpm != 0 {
			stmExtraCommand(&pattern[number], 'T', byte(bpm))
		}
	}
}
