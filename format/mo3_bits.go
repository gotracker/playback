package format

import (
	"errors"
	"io"
)

const mo3MusicLimit = 32 << 20

var errMO3 = errors.New("invalid MO3 data")

type mo3Bits struct {
	src  io.ByteReader
	bits byte
	left byte
	err  error
}

func (stream *mo3Bits) octet() byte {
	if stream.err != nil {
		return 0
	}

	value, err := stream.src.ReadByte()
	stream.err = err
	return value
}

func (stream *mo3Bits) take(count int) int {
	var value int
	for range count {
		if stream.left == 0 {
			stream.bits = stream.octet()
			stream.left = 8
		}

		stream.left--
		value = value<<1 | int(stream.bits>>stream.left&1)
	}

	return value
}

func (stream *mo3Bits) integer(limit int) int {
	value := 1
	for {
		value = value<<1 | stream.take(1)
		if value > limit {
			stream.err = errMO3
			return 0
		}

		if stream.take(1) == 0 {
			return value
		}
	}
}

func mo3Unpack(src io.ByteReader, size int) ([]byte, error) {
	if size < 1 || size > mo3MusicLimit {
		return nil, errMO3
	}

	stream := mo3Bits{src: src}
	data := make([]byte, 1, min(size, 65536))
	data[0] = stream.octet()
	var distance int
	for len(data) < size && stream.err == nil {
		if stream.take(1) == 0 {
			data = append(data, stream.octet())
			continue
		}

		var extra int
		if code := stream.integer(len(data)/256 + 3); code >= 3 {
			distance = (code-3)*256 + int(stream.octet()) + 1
			extra = 1
			if distance > 1280 {
				extra++
			}

			if distance > 32000 {
				extra++
			}
		}

		length := stream.take(2)
		if length == 0 {
			length = stream.integer(size-len(data)) + 2
		}

		length += extra
		if distance == 0 || distance > len(data) || length > size-len(data) || stream.err != nil {
			return nil, errMO3
		}

		for range length {
			data = append(data, data[len(data)-distance])
		}
	}

	if stream.err != nil {
		return nil, io.ErrUnexpectedEOF
	}

	return data, nil
}
