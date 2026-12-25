package format

import (
	"bytes"
	"io"
)

type mo3Cursor struct {
	data []byte
	err  error
}

func (input *mo3Cursor) take(size int) []byte {
	if size < 0 || size > len(input.data) {
		input.err = io.ErrUnexpectedEOF
		input.data = nil
		return nil
	}

	chunk := input.data[:size:size]
	input.data = input.data[size:]
	return chunk
}

func (input *mo3Cursor) text() []byte {
	end := bytes.IndexByte(input.data, 0)
	if end < 0 {
		input.err = io.ErrUnexpectedEOF
		input.data = nil
		return nil
	}

	return input.take(end + 1)[:end]
}

func (input *mo3Cursor) chunk(limit uint32) []byte {
	length := input.take(4)
	if length == nil {
		return nil
	}

	size := mo3LE.Uint32(length)
	if size > limit {
		input.err = errMO3
		input.data = nil
		return nil
	}

	return input.take(int(size))
}

type mo3Record struct {
	name, filename, header []byte
}

func (input *mo3Cursor) record(version byte, size int) mo3Record {
	record := mo3Record{name: input.text()}
	if version == 5 {
		record.filename = input.text()
	}

	record.header = input.take(size)
	return record
}
