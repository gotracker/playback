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
	var index, streamChannels int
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

				streamChannels = int(packet[11])
				if streamChannels == 0 || streamChannels != channels && !(allowMono && streamChannels == 1) {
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
				return validVorbisSetup(packet[7:], streamChannels)
			}

			index++
			packet = packet[:0]
		}
	}
}

func validVorbisSetup(setup []byte, channels int) bool {
	stream := vorbisBits{data: setup}
	var books [256]bool
	if !validVorbisCodebooks(&stream, &books) {
		return false
	}

	read := stream.read
	for range read(6) + 1 {
		if read(16) != 0 {
			return false
		}
	}

	floors := read(6) + 1
	for range floors {
		if !validVorbisFloor(&stream, &books) {
			return false
		}
	}

	residues := read(6) + 1
	for range residues {
		if !validVorbisResidue(&stream, &books) {
			return false
		}
	}

	mappings := read(6) + 1
	for range mappings {
		if read(16) != 0 {
			return false
		}

		submaps := 1
		if read(1) != 0 {
			submaps = read(4) + 1
		}

		if read(1) != 0 {
			width := bits.Len(uint(channels - 1))
			for range read(8) + 1 {
				magnitude, angle := read(width), read(width)
				if magnitude == angle || magnitude >= channels || angle >= channels {
					return false
				}
			}
		}

		if read(2) != 0 {
			return false
		}

		if submaps > 1 {
			for range channels {
				if read(4) >= submaps {
					return false
				}
			}
		}

		for range submaps {
			stream.offset += 8
			if read(8) >= floors || read(8) >= residues {
				return false
			}
		}
	}

	for range read(6) + 1 {
		stream.offset++
		if read(16) != 0 || read(16) != 0 || read(8) >= mappings {
			return false
		}
	}

	return read(1) == 1
}

func validVorbisCodebooks(stream *vorbisBits, books *[256]bool) bool {
	const (
		codebookBudget = 4 << 20
		maxCodeLength  = 32
	)

	read := stream.read
	budget := codebookBudget
	for book := range read(8) + 1 {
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

			books[book] = true
		} else if read(1) == 0 {
			stream.offset += entries * 5
			books[book] = true
		} else {
			for range entries {
				if read(1) != 0 {
					books[book] = true
					stream.offset += 5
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

		stream.offset += 64
		width := read(4) + 1
		stream.offset += 1 + values*width
	}

	return stream.offset < len(stream.data)*8
}

func validVorbisFloor(stream *vorbisBits, books *[256]bool) bool {
	read := stream.read
	switch read(16) {
	case 0:
		stream.offset += 8 + 16 + 16 + 6 + 8
		for range read(4) + 1 {
			if !books[read(8)] {
				return false
			}
		}
	case 1:
		var partitions [16]int
		var classes int
		for range read(5) {
			class := read(4)
			partitions[class]++
			classes = max(classes, class+1)
		}

		var points int
		for class := range classes {
			points += partitions[class] * (read(3) + 1)
			subclasses := read(2)
			if subclasses != 0 && !books[read(8)] {
				return false
			}

			for range 1 << subclasses {
				if number := read(8); number != 0 && !books[number-1] {
					return false
				}
			}
		}

		stream.offset += 2
		width := read(4)
		stream.offset += points * width
	default:
		return false
	}

	return stream.offset < len(stream.data)*8
}

func validVorbisResidue(stream *vorbisBits, books *[256]bool) bool {
	read := stream.read
	if read(16) > 2 {
		return false
	}

	begin, end := read(24), read(24)
	if begin > end {
		return false
	}

	stream.offset += 24
	classes := read(6) + 1
	if !books[read(8)] {
		return false
	}

	var references int
	for range classes {
		cascade := read(3)
		if read(1) != 0 {
			cascade |= read(5) << 3
		}

		references += bits.OnesCount8(uint8(cascade))
	}

	for range references {
		if !books[read(8)] {
			return false
		}
	}

	return stream.offset < len(stream.data)*8
}
