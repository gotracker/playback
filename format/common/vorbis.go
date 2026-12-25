package common

import (
	"encoding/binary"
	"io"
	"math"
	"math/bits"
)

func ValidVorbisHeaders(source io.Reader, channels int, allowMono bool) bool {
	const headerLimit = 1 << 20
	order := binary.LittleEndian
	input := io.LimitReader(source, headerLimit)
	var header [27]byte
	var lacing [255]byte
	var packet []byte
	var index int
	for {
		if _, err := io.ReadFull(input, header[:]); err != nil || string(header[:4]) != "OggS" || header[4] != 0 || header[26] == 0 {
			return false
		}

		segments := lacing[:header[26]]
		if _, err := io.ReadFull(input, segments); err != nil {
			return false
		}

		for _, count := range segments {
			start := len(packet)
			packet = append(packet, make([]byte, count)...)
			if _, err := io.ReadFull(input, packet[start:]); err != nil {
				return false
			}

			if count == 255 {
				continue
			}

			if len(packet) < 8 || string(packet[1:7]) != "vorbis" || int(packet[0]) != index*2+1 {
				return false
			}

			switch index {
			case 0:
				if len(packet) != 30 || order.Uint32(packet[7:]) != 0 || order.Uint32(packet[12:]) == 0 || packet[29]&1 == 0 {
					return false
				}

				if int(packet[11]) != channels && !(allowMono && packet[11] == 1) {
					return false
				}

				if packet[28]&15 < 6 || packet[28]>>4 > 13 || packet[28]&15 > packet[28]>>4 {
					return false
				}

			case 1:
				if len(packet) < 16 {
					return false
				}

				vendor := order.Uint32(packet[7:])
				if vendor > uint32(len(packet)-16) {
					return false
				}

				comments := packet[11+vendor:]
				count := order.Uint32(comments)
				comments = comments[4:]
				for range count {
					if len(comments) < 4 || order.Uint32(comments) > uint32(len(comments)-4) {
						return false
					}

					comments = comments[4+order.Uint32(comments):]
				}

				if len(comments) == 0 || comments[0]&1 == 0 {
					return false
				}

			case 2:
				return validVorbisCodebooks(packet[7:])
			}

			index++
			packet = packet[:0]
		}
	}
}

func validVorbisCodebooks(setup []byte) bool {
	var offset int
	read := func(count int) int {
		if offset+count > len(setup)*8 {
			offset = len(setup)*8 + 1
			return 0
		}

		var value int
		for bit := range count {
			value |= int(setup[offset/8]>>(offset%8)&1) << bit
			offset++
		}

		return value
	}

	const (
		codebookBudget = 4 << 20
		maxCodeLength  = 32
	)

	budget := codebookBudget
	for range read(8) + 1 {
		if read(24) != 0x564342 {
			return false
		}

		dimensions, entries := read(16), read(24)
		if dimensions == 0 || dimensions > 256 || entries == 0 || entries > budget/2 {
			return false
		}

		budget -= entries * 2
		if read(1) != 0 {
			remaining := entries
			for length := read(5) + 1; remaining > 0 && length <= maxCodeLength; length++ {
				remaining -= read(bits.Len(uint(remaining)))
			}

			if remaining != 0 {
				return false
			}
		} else if read(1) == 0 {
			offset += entries * 5
		} else {
			for range entries {
				if read(1) != 0 {
					offset += 5
				}
			}
		}

		lookup := read(4)
		if lookup == 0 {
			continue
		}

		if lookup > 2 || entries > budget/dimensions {
			return false
		}

		values := entries * dimensions
		budget -= values
		if lookup == 1 {
			values = int(math.Pow(float64(entries), 1/float64(dimensions)))
			if math.Pow(float64(values+1), float64(dimensions)) <= float64(entries) {
				values++
			}
		}

		offset += 64
		width := read(4) + 1
		offset += 1 + values*width
	}

	return offset < len(setup)*8
}
