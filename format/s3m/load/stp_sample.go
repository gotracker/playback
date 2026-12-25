package load

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
)

type stpSample struct {
	name, path         []byte
	length, start, end uint32
	rate               uint32
	level              byte
	sections           [][2]uint32
	pcm                []byte
}

func (sample *stpSample) readHeader(buf *bytes.Buffer, version, size int) error {
	const (
		fixedText  = 62
		commonSize = 20
	)

	long := binary.BigEndian.Uint32
	if version == 2 {
		prefix := buf.Next(4)
		if len(prefix) != 4 || long(prefix) < 2 || long(prefix)-2 > uint32(buf.Len()) {
			return errInvalidModule
		}

		size = int(long(prefix) - 2)
	}

	chunk := buf.Next(size)
	if len(chunk) != size {
		return io.ErrUnexpectedEOF
	}

	offset := fixedText
	if version < 2 {
		if size < fixedText+commonSize {
			return errInvalidModule
		}

		sample.path, _, _ = bytes.Cut(chunk[:31], []byte{0})
		sample.name, _, _ = bytes.Cut(chunk[32:fixedText], []byte{0})
	} else {
		pathEnd := bytes.IndexByte(chunk[:min(size, 257)], 0)
		if pathEnd < 0 || pathEnd+2 > size {
			return errInvalidModule
		}

		sample.path = chunk[:pathEnd]
		offset = pathEnd + 2
		nameEnd := bytes.IndexByte(chunk[offset:min(size, offset+31)], 0)
		if nameEnd < 0 {
			return errInvalidModule
		}

		sample.name = chunk[offset : offset+nameEnd]
		offset = (offset + nameEnd + 2) &^ 1
	}

	if size-offset < commonSize {
		return io.ErrUnexpectedEOF
	}

	header := chunk[offset:]
	sample.length, sample.level = long(header), min(header[4], 64)
	sample.start = min(long(header[6:]), sample.length)
	sample.end = sample.start + min(long(header[10:]), sample.length-sample.start)
	sample.rate = 8363
	if version == 2 {
		fine := int8(header[18] << 3)
		sample.rate = uint32(math.Round(8363 * math.Exp2(float64(fine)/(128*12))))
	}

	if version == 0 {
		return nil
	}

	count := buf.Next(2)
	if len(count) != 2 {
		return io.ErrUnexpectedEOF
	}

	loops := int(binary.BigEndian.Uint16(count))
	if loops == 0 && sample.end > sample.start {
		sample.sections = append(sample.sections, [2]uint32{sample.start, sample.end})
		return nil
	}

	if loops > buf.Len()/8 {
		return io.ErrUnexpectedEOF
	}

	sample.sections = make([][2]uint32, loops)
	for number := range sample.sections {
		entry := buf.Next(8)
		start, length := long(entry), long(entry[4:])
		if start >= sample.length || length == 0 || length > sample.length-start {
			return errInvalidModule
		}

		sample.sections[number] = [2]uint32{start, start + length}
	}

	return nil
}

func (sample *stpSample) readPCM(buf *bytes.Buffer, budget int) error {
	if sample.length > uint32(buf.Len()) {
		return io.ErrUnexpectedEOF
	}

	raw := buf.Next(int(sample.length))
	if len(sample.sections) < 2 {
		if len(raw) > budget {
			return errInvalidModule
		}

		sample.pcm = raw
		return nil
	}

	var size int
	for _, span := range sample.sections {
		size += int(span[1] - span[0])
		if size > budget {
			return errInvalidModule
		}
	}

	sample.pcm = make([]byte, 0, size)
	for number, span := range sample.sections {
		start := len(sample.pcm)
		sample.pcm = append(sample.pcm, raw[span[0]:span[1]]...)
		sample.sections[number] = [2]uint32{uint32(start), uint32(len(sample.pcm))}
	}

	sample.start, sample.end = 0, uint32(size)
	return nil
}

func (sample *stpSample) instrument(pcm []byte, start, end uint32) s3mfile.SCRSFull {
	result := amfPCM(pcm, sample.name, sample.rate, sample.level, start, end, false)
	copy(result.Head.Filename[:], sample.path)
	return result
}
