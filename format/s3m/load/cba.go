package load

import (
	"bytes"
	"encoding/binary"
	"io"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	cbaMagic      = "CBA\xf9"
	cbaHeaderSize = 332
	cbaSampleSize = 48
	cbaRows       = 64
	cbaCellSize   = 5
	cbaLoop       = 0x08
)

func CBA(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [cbaHeaderSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	channels, count, slots := int(header[39]), int(header[40])+1, int(header[42])
	speed, bpm := int(header[43]), int(header[44])
	if string(header[:4]) != cbaMagic || header[36] != 0x1a || channels == 0 || channels > 32 || speed == 0 || bpm < 32 {
		return nil, errInvalidModule
	}

	orders, _, _ := bytes.Cut(header[77:][:header[41]], []byte{0xff})
	var playable bool
	for _, order := range orders {
		if order == 0xfe {
			continue
		}

		if int(order) >= count {
			return nil, errInvalidModule
		}

		playable = true
	}

	if !playable {
		return nil, errInvalidModule
	}

	body, err := amfBody(reader)
	if err != nil {
		return nil, err
	}

	bankSize := slots * cbaSampleSize
	pcmOffset := bankSize + count*channels*cbaRows*cbaCellSize
	messageSize := int(binary.LittleEndian.Uint16(header[37:]))
	if len(body) < pcmOffset+messageSize {
		return nil, io.ErrUnexpectedEOF
	}

	pcm := body[pcmOffset : len(body)-messageSize]
	samples := make([]s3mfile.SCRSFull, slots)
	for slot := range samples {
		info := body[slot*cbaSampleSize:]
		length := binary.LittleEndian.Uint32(info[36:])
		if length > uint32(len(pcm)) {
			return nil, io.ErrUnexpectedEOF
		}

		var start, end uint32
		if info[32]&cbaLoop != 0 {
			start, end = binary.LittleEndian.Uint32(info[40:]), binary.LittleEndian.Uint32(info[44:])
			if start >= end || end > length {
				return nil, errInvalidModule
			}
		}

		raw := pcm[:length:length]
		pcm = pcm[length:]
		for offset := 1; offset < len(raw); offset++ {
			raw[offset] += raw[offset-1]
		}

		rate := binary.LittleEndian.Uint16(info[34:])
		samples[slot] = amfPCM(raw, info[:32], uint32(rate), info[33], start, end, false)
	}

	data, err := importedSong(orders, speed, bpm, channels, 0, samples, true, features)
	if err != nil {
		return nil, err
	}

	data.Name = dsmText(header[4:36])
	for lane := range data.ChannelSettings {
		position := min(255, int(header[45+lane])*2)
		data.ChannelSettings[lane].InitialPanning = panning.FromMOD(byte(position))
	}

	for slot, sample := range data.Instruments {
		info := body[slot*cbaSampleSize:]
		sample.Static.Name = dsmText(info[:32])
		if rate := binary.LittleEndian.Uint16(info[34:]); rate != 0 {
			sample.SampleRate = frequency.Frequency(rate)
		}
	}

	events := body[bankSize:pcmOffset]
	data.Patterns = make([]song.Pattern, count)
	for number := range data.Patterns {
		pattern := importedPattern(cbaRows, channels)
		for _, target := range pattern {
			row := target.(layout.Row)
			for lane := range row {
				cbaCell(row, lane, events[:cbaCellSize])
				events = events[cbaCellSize:]
			}
		}

		data.Patterns[number] = pattern
	}

	return data, nil
}

func cbaCell(row layout.Row, lane int, event []byte) {
	instrument, note, level, command, param := event[0], event[1], event[2], event[3], event[4]
	pitch := s3mfile.Note(0xff)
	switch {
	case note == 0xff:
		pitch = 0xfe
	case note > 0 && note <= 96:
		pitch = amfPitch(int(note) - 1)
	}

	if pitch != 0xff || instrument != 0 {
		setNote(row, lane, pitch, instrument)
	}

	if level != 0 {
		setVolume(row, lane, min(level, 65)-1)
	}

	switch {
	case command > 0 && command < 0x0f:
		dsmEffect(row, lane, command-1, param)
	case command == 0x18:
		setCommand(row, lane, 'Q', param)
	case command >= 0x10 && command <= 0x1e:
		value := min(param, 15)
		switch command {
		case 0x13, 0x16:
			value &= 3
		case 0x19, 0x1a, 0x1c:
			if value == 0 {
				return
			}

			if command == 0x1a {
				value = min(value, 14)
			}
		case 0x1b:
			if value == 0 {
				setNote(row, lane, 0xfe, instrument)
				return
			}
		case 0x1e:
			setCommand(row, lane, 'S', 0xf0|value)
			return
		}

		dsmEffect(row, lane, 0x0e, (command-0x0f)<<4|value)
	case command == 0x1f:
		setCommand(row, lane, 'A', param)
	case command == 0x20:
		setCommand(row, lane, 'T', param)
	}
}
