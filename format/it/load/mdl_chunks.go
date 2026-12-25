package load

import (
	"encoding/binary"
	"fmt"
	"io"
)

const (
	mdlMagic        = "DMDL"
	dbmMagic        = "DBM0"
	mdlDBMSizeLimit = 128 << 20
)

func readMDLDBMChunks(reader io.Reader, magic string) (byte, map[string][]byte, error) {
	headerSize, idSize := 5, 2
	var order binary.ByteOrder = binary.LittleEndian
	if magic == dbmMagic {
		headerSize, idSize = 8, 4
		order = binary.BigEndian
	}

	var header [8]byte
	if _, err := io.ReadFull(reader, header[:headerSize]); err != nil {
		return 0, nil, err
	}

	version := header[4]
	if string(header[:4]) != magic || magic == mdlMagic && version >= 0x20 || magic == dbmMagic && version > 3 {
		return 0, nil, fmt.Errorf("%s: invalid header", magic)
	}

	data, err := io.ReadAll(io.LimitReader(reader, mdlDBMSizeLimit+1))
	if err != nil {
		return 0, nil, err
	}

	if len(data) > mdlDBMSizeLimit {
		return 0, nil, fmt.Errorf("%s: file too large", magic)
	}

	chunks := make(map[string][]byte)
	for len(data) > 0 {
		if len(data) < idSize+4 {
			return 0, nil, io.ErrUnexpectedEOF
		}

		id := string(data[:idSize])
		size := order.Uint32(data[idSize:])
		data = data[idSize+4:]
		if size > uint32(len(data)) {
			return 0, nil, io.ErrUnexpectedEOF
		}

		switch id {
		case "IN", "PA", "TR", "II", "VE", "PE", "FE", "IS", "SA",
			"NAME", "INFO", "SONG", "INST", "VENV", "PENV", "PATT", "SMPL", "DSPE", "MPEG":
			if _, exists := chunks[id]; exists {
				return 0, nil, fmt.Errorf("%s: duplicate chunk %q",
					magic,
					id)
			}

			chunks[id] = data[:size:size]
		}

		data = data[size:]
	}

	return version, chunks, nil
}
