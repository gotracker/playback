package load

import (
	"bytes"
	"encoding/binary"
	"io"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
)

const (
	dmfLoop        = 0x01
	dmf16Bit       = 0x02
	dmfCompression = 0x0c
	dmfHuffman     = 0x04
)

func dmfSamples(info, payload []byte, version byte) ([]s3mfile.SCRSFull, error) {
	if len(info) == 0 && len(payload) == 0 {
		return nil, nil
	}

	if len(info) == 0 {
		return nil, errInvalidModule
	}

	samples := make([]s3mfile.SCRSFull, info[0])
	bank, waves := bytes.NewBuffer(info[1:]), bytes.NewBuffer(payload)
	extra := 6
	if version == 1 {
		extra = 2
	} else if version >= 8 {
		extra += 8
	}

	remaining := uint32(amfMaxBytes)
	for number := range samples {
		nameSize := byte(30)
		if version >= 2 {
			var err error
			nameSize, err = bank.ReadByte()
			if err != nil {
				return nil, err
			}
		}

		name := bytes.TrimRight(bank.Next(int(nameSize)), " \x00")
		header := bank.Next(16 + extra)
		block := waves.Next(4)
		if len(header) != 16+extra || len(block) != 4 {
			return nil, io.ErrUnexpectedEOF
		}

		stored := binary.LittleEndian.Uint32(block)
		size := binary.LittleEndian.Uint32(header)
		if stored > uint32(waves.Len()) || size > remaining {
			return nil, errInvalidModule
		}

		remaining -= size
		wave := waves.Next(int(stored))
		flags := header[15]
		switch flags & dmfCompression {
		case 0:
			if size > stored {
				return nil, io.ErrUnexpectedEOF
			}

			wave = wave[:size]
		case dmfHuffman:
			var err error
			wave, err = dmfUnpack(wave, int(size))
			if err != nil {
				return nil, err
			}
		default:
			return nil, errInvalidModule
		}

		var start, end uint32
		if flags&dmfLoop != 0 {
			start, end = binary.LittleEndian.Uint32(header[4:]), binary.LittleEndian.Uint32(header[8:])
		}

		wide := flags&dmf16Bit != 0
		if wide {
			if size%2 != 0 {
				return nil, errInvalidModule
			}

			start, end = start/2, end/2
		}

		volume := byte(64)
		if header[14] != 0 {
			volume = byte((int(header[14]) + 1) / 4)
		}

		rate := uint32(binary.LittleEndian.Uint16(header[12:]))
		samples[number] = amfPCM(wave, name, rate, volume, start, end, wide)
		if version >= 8 {
			copy(samples[number].Head.Filename[:], bytes.TrimRight(header[16:24], " \x00"))
		}
	}

	return samples, nil
}

func dmfUnpack(packed []byte, size int) ([]byte, error) {
	const (
		nodeBits = 9
		maxNodes = 255
	)

	if size == 0 {
		return nil, nil
	}

	if size < 0 || size > amfMaxBytes || len(packed) > amfMaxBytes {
		return nil, errInvalidModule
	}

	var tree [maxNodes]struct {
		child [2]int
		delta byte
	}

	var bit, used int
	var readNode func() (int, error)
	readNode = func() (int, error) {
		if used == maxNodes || len(packed)*8-bit < nodeBits {
			return 0, errInvalidModule
		}

		number := used
		used++
		value := binary.LittleEndian.Uint16(packed[bit/8:]) >> (bit % 8)
		bit += nodeBits
		tree[number].delta = byte(value & 127)
		switch value >> 7 & 3 {
		case 0:
			return number, nil
		case 3:
			for branch := range 2 {
				child, err := readNode()
				if err != nil {
					return 0, err
				}

				tree[number].child[branch] = child
			}

			return number, nil
		default:
			return 0, errInvalidModule
		}
	}

	if _, err := readNode(); err != nil || used < 3 || size > (len(packed)*8-bit)/2 {
		return nil, errInvalidModule
	}

	out := make([]byte, size)
	var value byte
	for pos := range out {
		if bit >= len(packed)*8 {
			return nil, io.ErrUnexpectedEOF
		}

		sign := packed[bit/8] >> (bit % 8) & 1
		bit++
		node := &tree[0]
		for node.child[0] != 0 {
			if bit >= len(packed)*8 {
				return nil, io.ErrUnexpectedEOF
			}

			branch := packed[bit/8] >> (bit % 8) & 1
			bit++
			node = &tree[node.child[branch]]
		}

		delta := node.delta
		if sign != 0 {
			delta = ^delta
		}

		value += delta
		out[pos] = value
	}

	return out, nil
}
