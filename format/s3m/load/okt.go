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
	oktSlots      = 36
	oktHeaderSize = 32
	oktRate       = 8287
)

func Oktalyzer(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var magic [8]byte
	if _, err := io.ReadFull(reader, magic[:]); err != nil {
		return nil, err
	}

	if string(magic[:]) != "OKTASONG" {
		return nil, errInvalidModule
	}

	body, err := amfBody(reader)
	if err != nil {
		return nil, err
	}

	var modes, headers, orders []byte
	var blocks, waves [][]byte
	speed, length := 6, 0
	buf := bytes.NewBuffer(body)
	for buf.Len() != 0 {
		header := buf.Next(8)
		if len(header) != 8 {
			return nil, io.ErrUnexpectedEOF
		}

		size := binary.BigEndian.Uint32(header[4:])
		if size > uint32(buf.Len()) {
			return nil, io.ErrUnexpectedEOF
		}

		chunk := buf.Next(int(size))
		switch string(header[:4]) {
		case "CMOD":
			if modes == nil {
				modes = chunk
			}
		case "SAMP":
			if len(headers) == 0 {
				headers = chunk
			}
		case "SPEE", "PLEN":
			if len(chunk) < 2 {
				return nil, errInvalidModule
			}

			value := int(binary.BigEndian.Uint16(chunk))
			if header[0] == 'S' {
				speed = min(255, max(1, value))
			} else {
				length = value
			}
		case "PATT":
			orders = chunk
		case "PBOD":
			if len(blocks) == 256 {
				return nil, errInvalidModule
			}

			blocks = append(blocks, chunk)
		case "SBOD":
			if len(chunk) > 0 && len(waves) < oktSlots {
				waves = append(waves, chunk)
			}
		}
	}

	if len(modes) < 8 || length == 0 || length > min(256, len(orders)) || len(blocks) == 0 || len(headers)%oktHeaderSize != 0 || len(headers) > oktSlots*oktHeaderSize {
		return nil, errInvalidModule
	}

	orders = orders[:length]
	var playable, stopped bool
	for _, order := range orders {
		switch index.Pattern(order) {
		case index.NextPattern:
			continue
		case index.InvalidPattern:
			stopped = true
		default:
			if int(order) >= len(blocks) {
				return nil, errInvalidModule
			}

			playable = playable || !stopped
		}
	}

	if !playable {
		return nil, errInvalidModule
	}

	var pan []byte
	var paired [8]int
	for physical, position := range [...]byte{64, 192, 192, 64} {
		if binary.BigEndian.Uint16(modes[physical*2:]) != 0 {
			paired[len(pan)], paired[len(pan)+1] = 1, -1
			pan = append(pan, position)
		}

		pan = append(pan, position)
	}

	var unlooped [oktSlots]bool
	patterns := make([]song.Pattern, len(blocks))
	for number, block := range blocks {
		patterns[number], err = oktPattern(block, paired[:len(pan)], headers, &unlooped)
		if err != nil {
			return nil, err
		}
	}

	samples, err := oktSamples(headers, waves, unlooped)
	if err != nil {
		return nil, err
	}

	data, err := importedSong(orders, speed, 125, len(pan), 0, samples, true, features)
	if err != nil {
		return nil, err
	}

	data.Patterns = patterns
	for lane, position := range pan {
		data.ChannelSettings[lane].InitialPanning = panning.FromMOD(position)
	}

	return data, nil
}

func oktLoop(header []byte) (uint32, uint32) {
	start := uint32(binary.BigEndian.Uint16(header[24:])) * 2
	length := uint32(binary.BigEndian.Uint16(header[26:])) * 2
	if length <= 2 || start+length > binary.BigEndian.Uint32(header[20:]) {
		return 0, 0
	}

	return start, start + length
}

func oktSamples(headers []byte, waves [][]byte, unlooped [oktSlots]bool) ([]s3mfile.SCRSFull, error) {
	samples := make([]s3mfile.SCRSFull, len(headers)/oktHeaderSize)
	for slot := range len(headers) / oktHeaderSize {
		header := headers[slot*oktHeaderSize:][:oktHeaderSize]
		size := binary.BigEndian.Uint32(header[20:]) &^ 1
		var raw []byte
		if size != 0 {
			if len(waves) == 0 || size > uint32(len(waves[0])) {
				return nil, io.ErrUnexpectedEOF
			}

			raw, waves = waves[0][:size], waves[1:]
		}

		level := byte(min(binary.BigEndian.Uint16(header[28:]), 64))
		start, end := oktLoop(header)
		samples[slot] = amfPCM(raw, header[:20], oktRate, level, start, end, false)
		if unlooped[slot] {
			for len(samples) < slot+oktSlots {
				samples = append(samples, amfPCM(nil, nil, oktRate, 0, 0, 0, false))
			}

			samples = append(samples, amfPCM(raw, header[:20], oktRate, level, 0, 0, false))
		}
	}

	return samples, nil
}

func oktPattern(block []byte, paired []int, headers []byte, unlooped *[oktSlots]bool) (song.Pattern, error) {
	if len(block) < 2 {
		return nil, io.ErrUnexpectedEOF
	}

	rows := int(binary.BigEndian.Uint16(block))
	if rows == 0 || rows > 256 || len(block)-2 < rows*len(paired)*4 {
		return nil, errInvalidModule
	}

	block = block[2:]
	pattern := importedPattern(rows, len(paired))
	for number, target := range pattern {
		row := target.(layout.Row)
		for lane, partner := range paired {
			note, slot, effect, param := block[0], block[1], block[2], block[3]
			block = block[4:]
			if note > 0 && note <= 36 && int(slot) < len(headers)/oktHeaderSize {
				header := headers[int(slot)*oktHeaderSize:]
				kind := binary.BigEndian.Uint16(header[30:])
				switch {
				case kind == 1 && partner != 0, kind == 0 && partner == 0:
					setNote(row, lane, 0xfe, 0)
				case partner != 0:
					if binary.BigEndian.Uint16(header[28:]) < 64 {
						setVolume(row, lane, 64)
					}

					if _, end := oktLoop(header); kind == 2 && end != 0 {
						unlooped[slot] = true
						slot += oktSlots
					}

					setNote(row, lane, amfPitch(int(min(note, 34))+35), slot+1)
				default:
					setNote(row, lane, amfPitch(int(note)+35), slot+1)
				}
			}

			if effect != 0 {
				oktEffect(row, lane, partner, effect, param)
			}
		}

		for lane, partner := range paired {
			if partner != 1 {
				continue
			}

			shared, other := lane+1, lane
			if !oktSharedVolume(row[shared].Command) {
				shared, other = other, shared
			}

			command := row[shared].Command
			if !oktSharedVolume(command) {
				continue
			}

			param := byte(row[shared].Info)
			if row[other].HasCommand() && !oktSharedVolume(row[other].Command) {
				cell := ultCell{Data: row[other], other: command + '@', param: param}
				cell.store(pattern, number, other)
			} else {
				setCommand(row, other, command+'@', param)
			}
		}
	}

	return pattern, nil
}

func oktSharedVolume(command byte) bool {
	return command == 'M'-'@' || command == 'N'-'@'
}

func oktEffect(row layout.Row, lane, partner int, effect, param byte) {
	invert := func(value byte) byte {
		return (24 - value) % 12
	}

	switch effect {
	case 1, 2:
		if param != 0 {
			setCommand(row, lane, 'G'-effect, param)
		}
	case 10, 11, 12:
		if param != 0 {
			if effect == 10 {
				param = invert(param>>4)<<4 | param&15
			} else if effect == 11 {
				param = param&0xf0 | invert(param&15)
			}

			setCommand(row, lane, 'J', param)
		}
	case 15:
		setCommand(row, lane, 'S', min(param, 1))
	case 25:
		setCommand(row, lane, 'B', param)
	case 27:
		setNote(row, lane, 0xfe, 0)
	case 28:
		if param > 0 && param < 32 {
			setCommand(row, lane, 'A', param)
		}
	case 31:
		command := byte('N')
		amount := param & 15
		switch {
		case param <= 64:
			if partner == 0 {
				setVolume(row, lane, param)
				return
			}

			command = 'M'
		case amount == 0 || param >= 0x80:
			return
		case param < 0x50:
			param = amount
		case param < 0x60:
			param = amount << 4
		case param < 0x70:
			param = 0xf0 | min(amount, 14)
		default:
			param = min(amount, 14)<<4 | 15
		}

		if partner == 0 {
			setCommand(row, lane, 'D', param)
			return
		}

		setCommand(row, lane, command, param)
	}
}
