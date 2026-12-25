package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	symMODLimit          = 128 << 20
	symMODMaxChunks      = 4096
	symMODInstrumentSize = 256
	symMODPositionSize   = 32
	symMODSequenceSize   = 16
	symMODEventSize      = 4
	symMODMaxSlots       = 256
)

type symMODModule struct {
	channels, trackRows int
	bpm, boost          int
	positions, events   []byte
	instruments, orders []byte
	samples             [][]byte
}

func readSymMOD(reader io.Reader) (*symMODModule, error) {
	var header [16]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	long := binary.BigEndian.Uint32
	channels := long(header[12:])
	if string(header[:4]) != "SymM" || long(header[4:]) != 1 || int32(long(header[8:])) != -1 || channels == 0 || channels > 256 {
		return nil, errors.New("SymMOD: invalid header")
	}

	data, err := io.ReadAll(io.LimitReader(reader, symMODLimit+1))
	if err != nil {
		return nil, err
	}

	if len(data) > symMODLimit {
		return nil, errors.New("SymMOD: file too large")
	}

	module := &symMODModule{channels: int(channels), bpm: 125, boost: 2500}
	remaining := symMODLimit
	for count := 0; len(data) != 0; count++ {
		if count >= symMODMaxChunks {
			return nil, errors.New("SymMOD: too many chunks")
		}

		if len(data) < 4 {
			return nil, io.ErrUnexpectedEOF
		}

		kind := int32(long(data))
		data = data[4:]
		if kind == -12 {
			module.samples = append(module.samples, nil)
			continue
		}

		if len(data) < 4 {
			return nil, io.ErrUnexpectedEOF
		}

		value := long(data)
		data = data[4:]
		switch kind {
		case -1, -3, -4, 11, 12:
			continue
		case -2:
			if value == 0 || value > 1024 {
				return nil, errors.New("SymMOD: invalid track length")
			}

			module.trackRows = int(value)
		case -5:
			if uint16(value) != symMODEventSize {
				return nil, errors.New("SymMOD: unsupported event size")
			}
		case -6:
			module.bpm = max(1, (int(min(value, 800))*124+50)/100)
		case -7:
			return nil, errors.New("SymMOD: external sample bank not supported")
		case 10:
			module.boost = int(min(value, 10000))
		case -10, -11, -13, -14, -15, -16, -17, -18, -19, -20, -21:
			if value > uint32(len(data)) {
				return nil, io.ErrUnexpectedEOF
			}

			block := data[:value:value]
			data = data[value:]
			if kind <= -19 || kind == -16 {
				continue
			}

			if kind != -11 {
				block, err = unpackSymMOD(block, remaining)
				if err != nil {
					return nil, err
				}
			}

			remaining -= len(block)
			if remaining < 0 {
				return nil, errors.New("SymMOD: decoded data too large")
			}

			if err := module.addBlock(kind, block); err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("SymMOD: unknown chunk %d", kind)
		}
	}

	if module.trackRows == 0 || len(module.instruments) == 0 || len(module.events) == 0 || len(module.positions) == 0 || len(module.orders) == 0 {
		return nil, errors.New("SymMOD: incomplete song")
	}

	if len(module.samples) > symMODMaxSlots || len(module.events)%(symMODEventSize*module.channels*module.trackRows) != 0 {
		return nil, errors.New("SymMOD: invalid sample count or pattern dimensions")
	}

	return module, nil
}

func (module *symMODModule) addBlock(kind int32, block []byte) error {
	var target *[]byte
	var stride int
	switch kind {
	case -10:
		target, stride = &module.positions, symMODPositionSize
	case -13:
		target, stride = &module.events, symMODEventSize
	case -14:
		if len(block) > symMODInstrumentSize*symMODMaxSlots {
			return errors.New("SymMOD: too many instruments")
		}

		target, stride = &module.instruments, symMODInstrumentSize
	case -15:
		target, stride = &module.orders, symMODSequenceSize
	case -11, -17, -18:
		if kind == -17 {
			var level byte
			for index, delta := range block {
				level += delta
				block[index] = level
			}
		} else if kind == -18 {
			symMODDelta16(block)
		}

		module.samples = append(module.samples, block)
		return nil
	}

	if *target != nil || len(block) == 0 || len(block)%stride != 0 {
		return fmt.Errorf("SymMOD: invalid or duplicate chunk %d", kind)
	}

	*target = block
	return nil
}

func unpackSymMOD(block []byte, remaining int) ([]byte, error) {
	if !bytes.HasPrefix(block, []byte("PACK\xff\xff")) {
		return block, nil
	}

	if len(block) < 10 {
		return nil, io.ErrUnexpectedEOF
	}

	size := binary.BigEndian.Uint32(block[6:])
	block = block[10:]
	const maxRatio = 170
	if size > uint32(remaining) || uint64(size) > uint64(len(block))*maxRatio {
		return nil, errors.New("SymMOD: excessive PACK output")
	}

	decoded := make([]byte, size)
	output := decoded
	for len(block) != 0 && block[0] != 0xff {
		kind := block[0]
		block = block[1:]
		count := 2
		if kind != 2 {
			if len(block) == 0 {
				return nil, io.ErrUnexpectedEOF
			}

			count = int(block[0])
			block = block[1:]
		}

		switch kind {
		case 0:
			if count > len(block) || count > len(output) {
				return nil, errors.New("SymMOD: invalid PACK literal")
			}

			copy(output, block[:count])
			block = block[count:]
		case 1, 2:
			if len(block) < 4 || count > len(output)/4 {
				return nil, errors.New("SymMOD: invalid PACK repeat")
			}

			for index := range count {
				copy(output[index*4:], block[:4])
			}

			block = block[4:]
			count *= 4
		case 3:
			if count > len(output) {
				return nil, errors.New("SymMOD: invalid PACK zero run")
			}
		default:
			return nil, errors.New("SymMOD: unknown PACK command")
		}

		output = output[count:]
	}

	if len(output) != 0 {
		return nil, io.ErrUnexpectedEOF
	}

	return decoded, nil
}

func symMODDelta16(data []byte) {
	const blockSize = 4096
	var pcm [blockSize]byte
	for len(data) >= blockSize {
		var value byte
		for index, delta := range data[:blockSize] {
			value += delta
			pcm[(index%(blockSize/2))*2+1-index/(blockSize/2)] = value
		}

		copy(data, pcm[:])
		data = data[blockSize:]
	}
}
