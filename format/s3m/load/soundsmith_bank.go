package load

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
)

const (
	ssSlots      = 15
	ssRAMSize    = 65536
	ssRecordSize = 92
	ssWaveOffset = 32
	ssWavePair   = 12
	ssPageSize   = 256
	ssBankLimit  = 1 << 20
)

type ssWave struct {
	pcm   []byte
	start int
	loop  bool
}

func soundSmithWave(pair, pcm []byte) ssWave {
	middle := len(pcm) / 2
	if end := bytes.IndexByte(pcm[middle:], 0); end >= 0 {
		pcm = pcm[:middle+end]
	}

	modeA, modeB := pair[3]>>1&3, pair[9]>>1&3
	loop := modeA == 0 || modeA == 1 && modeB == 3 || modeA == 3 && modeB != 2
	start := (int(pair[7]) - int(pair[1])) * ssPageSize
	if !loop || start < 0 || start >= len(pcm) {
		return ssWave{pcm: pcm}
	}

	return ssWave{pcm: pcm, start: start, loop: true}
}

func soundSmithDOC(raw []byte) ([]ssWave, error) {
	const table = 2 + ssRAMSize
	if len(raw) < table {
		return nil, io.ErrUnexpectedEOF
	}

	count := int(binary.LittleEndian.Uint16(raw))
	if count == 0 || count > ssSlots || len(raw)-table < count*ssRecordSize {
		return nil, errors.New("invalid DOC RAM instrument table")
	}

	waves := make([]ssWave, count)
	ram := raw[2:table]
	for slot := range waves {
		offset := table + slot*ssRecordSize + ssWaveOffset
		pair := raw[offset : offset+ssWavePair]
		address := int(pair[1]) * ssPageSize
		size := ssPageSize << (pair[2] & 7)
		if size > len(ram)-address {
			return nil, errors.New("wave outside DOC RAM")
		}

		waves[slot] = soundSmithWave(pair, ram[address:address+size])
	}

	return waves, nil
}

func soundSmithASIF(raw []byte) (ssWave, error) {
	if len(raw) < 12 || string(raw[:4]) != "FORM" || string(raw[8:12]) != "ASIF" {
		return ssWave{}, errors.New("invalid ASIF header")
	}

	length := binary.BigEndian.Uint32(raw[4:])
	if length < 4 || length > uint32(len(raw)-8) {
		return ssWave{}, errors.New("invalid ASIF form length")
	}

	var inst, wave []byte
	for chunks := raw[12 : length+8]; len(chunks) > 0; {
		if len(chunks) < 8 {
			return ssWave{}, io.ErrUnexpectedEOF
		}

		size := binary.BigEndian.Uint32(chunks[4:])
		if size > uint32(len(chunks)-8) {
			return ssWave{}, io.ErrUnexpectedEOF
		}

		payload := chunks[8 : 8+size]
		switch string(chunks[:4]) {
		case "INST":
			inst = payload
		case "WAVE":
			wave = payload
		}

		chunks = chunks[8+size:]
		if size&1 != 0 && len(chunks) != 0 {
			chunks = chunks[1:]
		}
	}

	if len(inst) == 0 || len(wave) == 0 {
		return ssWave{}, errors.New("missing ASIF instrument or wave")
	}

	counts := 1 + int(inst[0]) + ssWaveOffset
	fields := 1 + int(wave[0])
	if len(inst) < counts+2+ssWavePair || len(wave) < fields+6 {
		return ssWave{}, io.ErrUnexpectedEOF
	}

	if inst[counts] != 1 || inst[counts+1] != 1 || binary.LittleEndian.Uint16(wave[fields+2:]) != 1 {
		return ssWave{}, errors.New("unsupported multisample ASIF")
	}

	size := int(binary.LittleEndian.Uint16(wave[fields:]))
	start := int(binary.LittleEndian.Uint16(wave[fields+4:])) - 8
	if start <= 0 {
		start = fields + 16
	}

	if start < fields+6 || size == 0 || size > len(wave)-start {
		return ssWave{}, errors.New("invalid ASIF wave range")
	}

	return soundSmithWave(inst[counts+2:], wave[start:start+size]), nil
}
