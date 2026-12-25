package load

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
)

const (
	galaxySizeLimit  = 64 << 20
	j2bHeaderSize    = 24
	j2bMaxExpansion  = 1032
	j2bAMSignature   = "MUSE\xde\xad\xbe\xaf"
	j2bAMFFSignature = "MUSE\xde\xad\xba\xbe"
)

func galaxyReadExact(reader io.Reader, size uint32) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, int64(size)+1))
	if err != nil {
		return nil, err
	}

	if len(data) != int(size) {
		return nil, errors.New("Galaxy: stream length mismatch")
	}

	return data, nil
}

func unpackJ2B(reader io.Reader) ([]byte, error) {
	var header [j2bHeaderSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	switch string(header[:8]) {
	case j2bAMSignature, j2bAMFFSignature:
	default:
		return nil, errors.New("J2B: invalid signature")
	}

	fileSize := binary.LittleEndian.Uint32(header[8:])
	checksum := binary.LittleEndian.Uint32(header[12:])
	packedSize := binary.LittleEndian.Uint32(header[16:])
	plainSize := binary.LittleEndian.Uint32(header[20:])
	if packedSize == 0 || packedSize > galaxySizeLimit || fileSize != j2bHeaderSize+packedSize ||
		plainSize == 0 || plainSize > galaxySizeLimit || uint64(plainSize) > uint64(packedSize)*j2bMaxExpansion {
		return nil, errors.New("J2B: invalid packed or unpacked size")
	}

	packed, err := galaxyReadExact(reader, packedSize)
	if err != nil {
		return nil, err
	}

	if crc32.ChecksumIEEE(packed) != checksum {
		return nil, errors.New("J2B: compressed data checksum mismatch")
	}

	source := bytes.NewReader(packed)
	stream, err := zlib.NewReader(source)
	if err != nil {
		return nil, err
	}
	defer stream.Close()

	plain, err := galaxyReadExact(stream, plainSize)
	if err != nil {
		return nil, err
	}

	if source.Len() != 0 {
		return nil, errors.New("J2B: trailing compressed data")
	}

	return plain, nil
}
