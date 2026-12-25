package load

import (
	"errors"
	"fmt"
	"io"

	"github.com/gotracker/playback/index"
)

type medOrders struct {
	list   []byte
	blocks []int
	jumps  map[int]int
}

func (module *medSong) orders() (medOrders, error) {
	var orders medOrders
	count := medWord(module.settings[2:])
	if count == 0 || count > medMaxOrders {
		return orders, errors.New("MED: invalid song length")
	}

	blocks := len(module.blocks) / 4
	if blocks <= int(index.NextPattern) {
		for number := range blocks {
			orders.blocks = append(orders.blocks, number)
		}
	}

	appendBlock := func(number int) error {
		if number >= blocks || len(orders.list) >= medMaxOrders {
			return fmt.Errorf("MED: invalid block %d or order limit exceeded", number)
		}

		slot := number
		if blocks > int(index.NextPattern) {
			slot = 0
			for slot < len(orders.blocks) && orders.blocks[slot] != number {
				slot++
			}

			if slot == int(index.NextPattern) {
				return errors.New("MED: too many distinct blocks")
			}

			if slot == len(orders.blocks) {
				orders.blocks = append(orders.blocks, number)
			}
		}

		orders.list = append(orders.list, byte(slot))
		return nil
	}

	fields := module.settings[4:260]
	if module.version < 2 {
		for _, number := range fields[:count] {
			if err := appendBlock(int(number)); err != nil {
				return orders, err
			}
		}

		return orders, nil
	}

	sequences := medRange(module.data, medOffset(fields), medWord(fields[14:])*4)
	sections := medRange(module.data, medOffset(fields[4:]), count*2)
	if sequences == nil || sections == nil {
		return orders, errors.New("MED: invalid sequence or section table")
	}

	for section := range count {
		entry := medWord(sections[2*section:]) * 4
		if entry >= len(sequences) {
			return orders, errors.New("MED: missing play sequence")
		}

		const headerSize = 42
		offset := medOffset(sequences[entry:])
		header := medRange(module.data, offset, headerSize)
		if header == nil {
			return orders, errors.New("MED: invalid play sequence pointer")
		}

		length := medWord(header[40:])
		entries := medRange(module.data, offset+headerSize, length*2)
		if entries == nil || length > medMaxOrders {
			return orders, errors.New("MED: invalid play sequence length")
		}

		if module.name == "" {
			module.name = medName(header[:32])
		}

		if len(orders.list) != 0 {
			orders.list = append(orders.list, byte(index.NextPattern))
		}

		start := len(orders.list)
		for position := range length {
			number := medWord(entries[position*2:])
			if number < 0x8000 {
				if err := appendBlock(number); err != nil {
					return orders, err
				}
			}
		}

		if start == len(orders.list) {
			return orders, errors.New("MED: empty play sequence")
		}

		if offset := medOffset(header[32:]); offset != 0 {
			if err := orders.commands(module.data, offset, start); err != nil {
				return orders, err
			}
		}
	}

	for _, target := range orders.jumps {
		if target >= len(orders.list) {
			return orders, errors.New("MED: jump beyond song")
		}
	}

	return orders, nil
}

func (orders *medOrders) commands(data []byte, offset, start int) error {
	const (
		stop = 1
		jump = 2
		end  = 0xffff
	)

	for range medMaxOrders + 1 {
		field := medRange(data, offset, 2)
		if field == nil {
			return io.ErrUnexpectedEOF
		}

		if medWord(field) == end {
			return nil
		}

		position := start + medWord(field)
		header := medRange(data, offset, 4)
		if header == nil || position >= len(orders.list) {
			return errors.New("MED: invalid sequence command")
		}

		payload := medRange(data, offset+4, int(header[3]))
		if payload == nil {
			return io.ErrUnexpectedEOF
		}

		switch header[2] {
		case stop:
			orders.list[position] = byte(index.InvalidPattern)

		case jump:
			if len(payload) < 2 {
				return errors.New("MED: missing sequence jump target")
			}

			if orders.jumps == nil {
				orders.jumps = make(map[int]int)
			}

			orders.jumps[position] = medWord(payload)
			orders.list[position] = byte(index.NextPattern)
		}

		offset += 4 + len(payload)
	}

	return errors.New("MED: unterminated sequence commands")
}
