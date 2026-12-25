package load

import (
	"errors"
	"io"
	"math/bits"
)

func unpackAMS(packed []byte, escape byte, dst []byte) error {
	var plane, offset, expanded int
	for len(packed) > 0 {
		value, count := packed[0], 1
		packed = packed[1:]
		if value == escape {
			if len(packed) == 0 {
				return io.ErrUnexpectedEOF
			}

			count, packed = int(packed[0]), packed[1:]
			if count == 0 {
				count = 1
			} else if len(packed) == 0 {
				return io.ErrUnexpectedEOF
			} else {
				value, packed = packed[0], packed[1:]
			}
		}

		if count > len(dst)-expanded {
			return errors.New("AMS: oversized sample run")
		}

		expanded += count
		for range count {
			planeBits := bits.RotateLeft8(value, plane)
			for range 8 {
				dst[offset] |= (planeBits & 0x80) >> plane
				planeBits <<= 1
				offset++
				if offset == len(dst) {
					offset = 0
					plane++
				}
			}
		}
	}

	if expanded != len(dst) {
		return io.ErrUnexpectedEOF
	}

	var previous byte
	for index, delta := range dst {
		if delta > 0x80 {
			previous += delta & 0x7f
		} else {
			previous -= delta
		}

		dst[index] = previous
	}

	return nil
}
