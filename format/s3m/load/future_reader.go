package load

import (
	"encoding/binary"
	"errors"
	"io"
)

const (
	futureHeaderSize = 100
	futureChannels   = 4
	futureWaveCount  = 80
	futureOrderSize  = 13
	futureBlockSize  = 64
	futureMaxBlocks  = 256
	futureMaxOffset  = 0x80000
	futureFileLimit  = 2 * futureMaxOffset
)

type futureModule struct {
	fc14       bool
	orders     []byte
	patterns   []byte
	frequency  []byte
	volume     []byte
	sampleInfo []byte
	samples    []byte
	waveSizes  []byte
	waves      []byte
}

func readFutureModule(reader io.Reader) (*futureModule, error) {
	var header [futureHeaderSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	magic := string(header[:4])
	if magic != "SMOD" && magic != "FC14" {
		return nil, errors.New("Future Composer: invalid signature")
	}

	module := &futureModule{fc14: magic == "FC14", sampleInfo: header[40:]}
	orderStart := uint32(futureHeaderSize)
	if module.fc14 {
		orderStart += futureWaveCount
	}

	field := func(offset int) uint32 { return binary.BigEndian.Uint32(header[offset:]) }
	orderSize := field(4)
	if orderSize == 0 && field(8) > orderStart {
		orderSize = field(8) - orderStart
	}

	if orderSize < futureOrderSize || orderSize > futureMaxBlocks*futureOrderSize || orderSize%futureOrderSize > 1 {
		return nil, errors.New("Future Composer: invalid sequence size")
	}

	orderEnd := orderStart + orderSize
	for _, offset := range []int{8, 16, 24} {
		start, size := field(offset), field(offset+4)
		if start < orderEnd || start > futureMaxOffset || size == 0 || size > futureMaxBlocks*futureBlockSize || size%futureBlockSize != 0 {
			return nil, errors.New("Future Composer: invalid block table")
		}
	}

	if field(32) > futureMaxOffset || field(36) > futureMaxOffset {
		return nil, errors.New("Future Composer: invalid sample or wave field")
	}

	data, err := io.ReadAll(io.LimitReader(reader, futureFileLimit-futureHeaderSize+1))
	if err != nil {
		return nil, err
	}

	if len(data) > futureFileLimit-futureHeaderSize {
		return nil, errors.New("Future Composer: file too large")
	}

	end := uint32(len(data) + futureHeaderSize)
	if orderEnd > end || field(8)+field(12) > end || field(16)+field(20) > end || field(24)+field(28) > end || field(32) > end {
		return nil, io.ErrUnexpectedEOF
	}

	section := func(offset int) []byte {
		start := field(offset) - futureHeaderSize
		return data[start : start+field(offset+4)]
	}

	module.orders = data[orderStart-futureHeaderSize : orderEnd-futureHeaderSize-orderSize%futureOrderSize]
	module.patterns = section(8)
	module.frequency = section(16)
	module.volume = section(24)
	if field(32) >= orderEnd {
		module.samples = data[field(32)-futureHeaderSize:]
	}

	if module.fc14 {
		if field(36) > end {
			return nil, io.ErrUnexpectedEOF
		}

		module.waveSizes = data[:futureWaveCount]
		if field(36) >= orderEnd {
			module.waves = data[field(36)-futureHeaderSize:]
		}
	}

	return module, nil
}
