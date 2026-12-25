package load

import (
	"bytes"
	"io"
)

type dsymBits struct {
	data     []byte
	position int
}

func (bits *dsymBits) read(width int) (int, error) {
	if bits.position+width > len(bits.data)*8 {
		return 0, io.ErrUnexpectedEOF
	}

	start := bits.position / 8
	shift := bits.position & 7
	value := int(bits.data[start])
	if shift+width > 8 {
		value |= int(bits.data[start+1]) << 8
	}

	if shift+width > 16 {
		value |= int(bits.data[start+2]) << 16
	}

	bits.position += width
	return (value >> shift) & (1<<width - 1), nil
}

func (bits *dsymBits) finish(buf *bytes.Buffer) error {
	length := (bits.position + 31) / 32 * 4
	if length > buf.Len() {
		return io.ErrUnexpectedEOF
	}

	buf.Next(length)
	return nil
}

func dsymLZW(buf *bytes.Buffer, size int) ([]byte, error) {
	const (
		reset    = 256
		stop     = 257
		first    = 258
		capacity = 1 << 13
	)

	if size < 0 || size > amfMaxBytes {
		return nil, errInvalidModule
	}

	bits := dsymBits{data: buf.Bytes()}
	var prefix [capacity]uint16
	var suffix, stack [capacity]byte
	output := make([]byte, 0, min(size, buf.Len(), 1<<20))
	width, next, previous := 9, first, -1
	for {
		code, err := bits.read(width)
		if err != nil {
			return nil, err
		}

		if code == stop {
			if len(output) != size {
				return nil, errInvalidModule
			}

			return output, bits.finish(buf)
		}

		if code == reset {
			width, next, previous = 9, first, -1
			continue
		}

		if code > next || code == next && previous < 0 {
			return nil, errInvalidModule
		}

		entry := code
		if code == next {
			entry = previous
		}

		start := capacity
		for entry >= first {
			start--
			stack[start] = suffix[entry]
			entry = int(prefix[entry])
		}

		start--
		stack[start] = byte(entry)
		remaining := size - len(output)
		if capacity-start > remaining || code == next && capacity-start == remaining {
			return nil, errInvalidModule
		}

		output = append(output, stack[start:]...)
		if code == next {
			output = append(output, byte(entry))
		}

		if previous >= 0 && next < capacity && len(output) < size {
			prefix[next], suffix[next] = uint16(previous), byte(entry)
			next++
			if next == 1<<width && next < capacity {
				width++
			}
		}

		previous = code
	}
}

func dsymSigma(buf *bytes.Buffer, size int) ([]byte, error) {
	limit, err := buf.ReadByte()
	if err != nil || size < 1 || size > amfMaxBytes || size > buf.Len()*8 {
		return nil, errInvalidModule
	}

	limit = max(limit, 1)
	bits := dsymBits{data: buf.Bytes()}
	seed, err := bits.read(8)
	if err != nil {
		return nil, err
	}

	output := make([]byte, size)
	output[0] = byte(seed)
	width, remaining := 8, limit
	for position := 1; position < size; {
		value, err := bits.read(width)
		if err != nil {
			return nil, err
		}

		if value == 0 {
			if width == 9 {
				return nil, errInvalidModule
			}

			width++
			remaining = limit
			continue
		}

		delta := byte(value >> 1)
		if value&1 != 0 {
			delta = -delta
		}

		output[position] = output[position-1] + delta
		position++
		remaining--
		if value >= 1<<(width-1) {
			remaining = limit
		} else if remaining == 0 {
			width, remaining = max(1, width-1), limit
		}
	}

	return output, bits.finish(buf)
}

func dsymChunk(buf *bytes.Buffer, size int) ([]byte, error) {
	packing, err := buf.ReadByte()
	if err != nil {
		return nil, err
	}

	switch packing {
	case 0:
		if size < 0 || size > buf.Len() {
			return nil, io.ErrUnexpectedEOF
		}

		return buf.Next(size), nil
	case 1:
		return dsymLZW(buf, size)
	default:
		return nil, errInvalidModule
	}
}
