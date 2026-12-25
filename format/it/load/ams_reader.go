package load

import (
	"encoding/binary"
	"errors"
	"io"
	"strings"
)

const amsFileLimit = 64 << 20

type amsReader struct {
	data []byte
	err  error
}

func openAMS(reader io.Reader, magic string) (*amsReader, error) {
	var signature [7]byte
	if _, err := io.ReadFull(reader, signature[:]); err != nil {
		return nil, err
	}

	if string(signature[:]) != magic {
		return nil, errors.New("AMS: incorrect signature")
	}

	data, err := io.ReadAll(io.LimitReader(reader, amsFileLimit+1-int64(len(signature))))
	if err != nil {
		return nil, err
	}

	if len(data)+len(signature) > amsFileLimit {
		return nil, errors.New("AMS: input size limit exceeded")
	}

	return &amsReader{data: data}, nil
}

func (src *amsReader) take(size int) []byte {
	if size < 0 || size > len(src.data) {
		src.data = nil
		src.err = io.ErrUnexpectedEOF
		return nil
	}

	block := src.data[:size:size]
	src.data = src.data[size:]
	return block
}

func (src *amsReader) u8() byte {
	if data := src.take(1); data != nil {
		return data[0]
	}

	return 0
}

func (src *amsReader) u16() uint16 {
	if data := src.take(2); data != nil {
		return binary.LittleEndian.Uint16(data)
	}

	return 0
}

func (src *amsReader) u32() uint32 {
	if data := src.take(4); data != nil {
		return binary.LittleEndian.Uint32(data)
	}

	return 0
}

func (src *amsReader) name() string {
	return strings.TrimRight(string(src.take(int(src.u8()))), " \x00")
}
