package format

import (
	"io"
	"math"
	"math/bits"
)

func mo3VorbisHeaders(source io.Reader, channels int) bool {
	const headerLimit = 1 << 20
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
				if len(packet) != 30 || int(packet[11]) != channels || packet[28]&15 < 6 || packet[28]>>4 > 13 || packet[28]&15 > packet[28]>>4 {
					return false
				}
			case 1:
				if len(packet) < 15 {
					return false
				}

				vendor := mo3LE.Uint32(packet[7:])
				if vendor > uint32(len(packet)-15) || mo3LE.Uint32(packet[11+vendor:]) > uint32(len(packet)-15)/4 {
					return false
				}
			case 2:
				return mo3Codebooks(packet[7:])
			}

			index++
			packet = packet[:0]
		}
	}
}

func mo3Codebooks(setup []byte) bool {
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

	budget := 4 << 20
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
			for length := read(5) + 1; remaining > 0 && length <= 32; length++ {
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
		}

		offset += 64
		width := read(4) + 1
		offset += 1 + values*width
	}

	return offset < len(setup)*8
}
