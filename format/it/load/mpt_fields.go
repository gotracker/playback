package load

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"sort"
)

type mptFields map[string][][]byte

func (fields mptFields) value(id string) []byte {
	if values := fields[id]; len(values) == 1 {
		return values[0]
	}

	return nil
}

func (fields mptFields) number(id string, width, fallback int) int {
	if _, found := fields[id]; !found {
		return fallback
	}

	raw := fields.value(id)
	if len(raw) != width {
		return -1
	}

	switch width {
	case 1:
		return int(raw[0])
	case 2:
		return int(binary.LittleEndian.Uint16(raw))
	case 4:
		return int(binary.LittleEndian.Uint32(raw))
	}

	return -1
}

func mptAdaptive(input *bytes.Buffer, tagBits int) int {
	if input.Len() == 0 {
		return -1
	}

	width := 1 << (input.Bytes()[0] & byte(1<<tagBits-1))
	if width > input.Len() {
		return -1
	}

	var raw [8]byte
	copy(raw[:], input.Next(width))
	value := binary.LittleEndian.Uint64(raw[:]) >> tagBits
	if value > uint64(^uint(0)>>1) {
		return -1
	}

	return int(value)
}

func readMPTFields(data []byte, id string) (mptFields, error) {
	input := bytes.NewBuffer(data)
	if string(input.Next(3)) != "228" || !bytes.Equal(input.Next(1), []byte{byte(len(id))}) || string(input.Next(len(id))) != id {
		return nil, fmt.Errorf("MPTM: missing %s container", id)
	}

	flags, err := input.ReadByte()
	if err != nil || flags != 0x1f || !bytes.Equal(input.Next(3), []byte{8, 0, 1}) || mptAdaptive(input, 2) < 0 {
		return nil, fmt.Errorf("MPTM: unsupported or incomplete %s header", id)
	}

	idWidth, err := input.ReadByte()
	if err != nil || idWidth != 1 {
		return nil, fmt.Errorf("MPTM: unsupported %s item identifiers", id)
	}

	count := mptAdaptive(input, 2)
	mapStart := mptAdaptive(input, 2)
	payload := len(data) - input.Len()
	if mapStart < payload || mapStart > len(data) || count < 0 || count > (len(data)-mapStart)/4 || count > 16383 {
		return nil, fmt.Errorf("MPTM: invalid %s item directory", id)
	}

	directory := bytes.NewBuffer(data[mapStart:])
	fields := make(mptFields, count)
	ranges := make([]itRecord, 0, count)
	for range count {
		length := mptAdaptive(directory, 1)
		if length <= 0 || length > directory.Len() {
			return nil, fmt.Errorf("MPTM: invalid %s item identifier", id)
		}

		key := string(directory.Next(length))
		start := mptAdaptive(directory, 2)
		size := mptAdaptive(directory, 2)
		if start < payload || start > mapStart || size < 0 || size > mapStart-start {
			return nil, fmt.Errorf("MPTM: invalid %s item %q bounds", id, key)
		}

		if len(fields[key]) != 0 && !(id == "TC" && key == "2") {
			return nil, fmt.Errorf("MPTM: duplicate %s item %q", id, key)
		}

		fields[key] = append(fields[key], data[start:start+size])
		if size != 0 {
			ranges = append(ranges, itRecord{start, start + size})
		}
	}

	if directory.Len() != 0 {
		return nil, fmt.Errorf("MPTM: trailing %s directory bytes", id)
	}

	sort.Slice(ranges, func(left, right int) bool { return ranges[left].start < ranges[right].start })
	for index := 1; index < len(ranges); index++ {
		if ranges[index].start < ranges[index-1].end {
			return nil, fmt.Errorf("MPTM: overlapping %s items", id)
		}
	}

	return fields, nil
}
