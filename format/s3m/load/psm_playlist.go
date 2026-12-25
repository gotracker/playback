package load

import (
	"bytes"
	"encoding/binary"
	"io"
	"strconv"

	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
)

const psmChannels = 64

type psmPlaylist struct {
	name       string
	format     psmFormat
	channels   int
	orders     []int
	restart    int
	speed, bpm int
	pan        [psmChannels]panning.Panning
	level      [psmChannels]volume.Volume
}

func psmID(input []byte) (int, psmFormat, []byte, error) {
	if len(input) < 4 || input[0] != 'P' {
		return 0, 0, nil, errInvalidModule
	}

	format, start, end := psmNew, 1, 4
	if string(input[:4]) == "PATT" {
		format, start, end = psmSinaria, 4, 8
		if len(input) < end {
			return 0, 0, nil, io.ErrUnexpectedEOF
		}
	}

	number, err := strconv.ParseUint(string(bytes.Trim(input[start:end], " \x00")), 10, 16)
	if err != nil {
		return 0, 0, nil, errInvalidModule
	}

	return int(number), format, input[end:], nil
}

func (list *psmPlaylist) setPan(number int, kind byte, pan int) {
	if number >= psmChannels {
		return
	}

	switch kind {
	case 0:
		if pan >= 0 {
			list.pan[number] = panning.FromMOD(byte(pan) ^ 128)
		} else if list.pan[number] == panning.Surround {
			list.pan[number] = panning.FromMOD(128)
		}
	case 2:
		list.pan[number] = panning.Surround
	case 4:
		list.pan[number] = panning.FromMOD(128)
	}
}

func (list *psmPlaylist) read(input []byte) error {
	if len(input) < 11 || input[9] != 1 || input[10] == 0 || input[10] > psmChannels {
		return errInvalidModule
	}

	list.name, list.channels = dsmText(input[:9]), int(input[10])
	list.speed, list.bpm = 6, 125
	for number := range list.pan {
		list.pan[number] = panning.FromMOD(128)
		list.level[number] = 64
	}

	input = input[11:]
	for len(input) != 0 {
		tag, chunk, rest, err := dsmChunk(input)
		if err != nil {
			return err
		}

		input = rest
		switch tag {
		case "OPLH":
			if err := list.opcodes(chunk); err != nil {
				return err
			}
		case "PPAN":
			for number := range min(len(chunk)/2, psmChannels) {
				list.setPan(number, chunk[2*number], int(chunk[2*number+1]))
			}
		}
	}

	return nil
}

func (list *psmPlaylist) opcodes(input []byte) error {
	if len(input) < 2 {
		return io.ErrUnexpectedEOF
	}

	input = input[2:]
	var orderLines []int
	first, restart := len(list.orders), -1
	for line := 0; len(input) != 0 && input[0] != 0; line++ {
		opcode := input[0]
		input = input[1:]
		if opcode == 1 {
			number, format, rest, err := psmID(input)
			if err != nil || len(list.orders) >= 256 || list.format != 0 && list.format != format {
				return errInvalidModule
			}

			list.format, input = format, rest
			orderLines = append(orderLines, line)
			list.orders = append(list.orders, number)
			continue
		}

		sizes := [...]int{2: 4, 3: 3, 4: 2, 5: 2, 6: 1, 7: 1, 8: 1, 12: 6, 13: 3, 14: 2}
		if int(opcode) >= len(sizes) || sizes[opcode] == 0 || len(input) < sizes[opcode] {
			return errInvalidModule
		}

		args := input[:sizes[opcode]]
		input = input[len(args):]
		switch opcode {
		case 3, 4:
			restart = int(binary.LittleEndian.Uint16(args))
		case 5:
			list.setPan(int(args[0]), args[1], -1)
		case 7:
			list.speed = int(args[0])
		case 8:
			list.bpm = int(args[0])
		case 12:
			if !bytes.Equal(args, []byte{0, 255, 0, 0, 1, 0}) {
				return errInvalidModule
			}
		case 13:
			list.setPan(int(args[0]), args[2], int(args[1]))
		case 14:
			if args[0] < psmChannels {
				list.level[args[0]] = volume.Volume(args[1]/4 + 1)
			}
		}
	}

	for order, line := range orderLines {
		if line == restart {
			list.restart = first + order
			break
		}
	}

	return nil
}
