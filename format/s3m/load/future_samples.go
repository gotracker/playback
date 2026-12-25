package load

import (
	"bytes"
	"encoding/binary"
	"io"
)

const (
	futureSampleCount = 10
	futureOldWaves    = 47
	futureSubBase     = futureSampleCount + futureWaveCount
	futureSubCount    = 10
)

type futureSample struct {
	pcm       []byte
	loopStart int
	loopEnd   int
}

func (module *futureModule) sampleBank() ([]futureSample, error) {
	count := futureSampleCount + futureOldWaves
	if module.fc14 {
		count = futureSubBase
	}

	bank := make([]futureSample, count)
	data := module.samples
	readSample := func(slot int, info []byte) error {
		length := 2 * int(binary.BigEndian.Uint16(info))
		if length != 0 && module.fc14 {
			length += 2
		}

		start := int(binary.BigEndian.Uint16(info[2:]))
		loop := 2 * int(binary.BigEndian.Uint16(info[4:]))
		if loop <= 2 {
			start, loop = 0, 0
		}

		end := max(length, start+loop)
		if end > len(data) {
			return io.ErrUnexpectedEOF
		}

		bank[slot] = futureSample{pcm: data[:end:end], loopStart: start, loopEnd: start + loop}
		data = data[length:]
		return nil
	}

	const subHeaderSize = 16
	const subTableSize = subHeaderSize * futureSubCount
	for slot := range futureSampleCount {
		info := module.sampleInfo[slot*6:]
		if binary.BigEndian.Uint16(info) == 0 {
			continue
		}

		if module.fc14 && bytes.HasPrefix(data, []byte("SSMP")) {
			if len(data) < 4+subTableSize {
				return nil, io.ErrUnexpectedEOF
			}

			if len(bank) == futureSubBase {
				bank = append(bank, make([]futureSample, futureSampleCount*futureSubCount)...)
			}

			headers := data[4 : 4+subTableSize]
			data = data[4+subTableSize:]
			for sub := range futureSubCount {
				if err := readSample(futureSubBase+slot*futureSubCount+sub, headers[sub*subHeaderSize+4:]); err != nil {
					return nil, err
				}
			}

			continue
		}

		if err := readSample(slot, info); err != nil {
			return nil, err
		}
	}

	if !module.fc14 {
		for wave := range futureOldWaves {
			pcm := futureBuiltin(wave)
			bank[futureSampleCount+wave] = futureSample{pcm: pcm, loopEnd: len(pcm)}
		}

		return bank, nil
	}

	waves := module.waves
	for wave, words := range module.waveSizes {
		length := 2 * int(words)
		if length > len(waves) {
			return nil, io.ErrUnexpectedEOF
		}

		bank[futureSampleCount+wave] = futureSample{pcm: waves[:length:length], loopEnd: length}
		waves = waves[length:]
	}

	return bank, nil
}

func futureBuiltin(wave int) []byte {
	switch {
	case wave < 16:
		pcm := make([]byte, 32)
		for frame := range 16 {
			distance := max(8-frame, frame-8)
			pcm[frame] = byte(-8 * distance)
			pcm[16+frame] = byte(8*distance - 1)
			if frame < wave {
				pcm[16+frame] = byte(8*distance - 128)
			}
		}

		pcm[1] = pcm[0]
		return pcm

	case wave < 40:
		length, negative, low := 32, wave, byte(0x81)
		if wave >= 30 {
			low = 0x80
		}

		if wave >= 32 {
			length, negative = 16, max(2, 40-wave)
		}

		pcm := bytes.Repeat([]byte{0x7f}, length)
		for frame := range negative {
			pcm[frame] = low
		}

		return pcm

	case wave == 40 || wave == 41:
		pcm := make([]byte, 32>>(wave-40))
		for frame := range pcm {
			pcm[frame] = byte(frame*256/len(pcm) - 128)
		}

		pcm[1] = pcm[0]
		if wave == 40 {
			pcm[31] = 127
		}

		return pcm

	case wave == 42:
		return []byte{69, 69, 121, 125, 122, 119, 112, 102, 97, 88, 83, 77, 44, 32, 24, 18, 4, 219, 211, 205, 198, 188, 181, 174, 168, 163, 157, 153, 147, 142, 139, 138}

	case wave == 43:
		return []byte{69, 69, 121, 125, 122, 119, 112, 102, 91, 75, 67, 55, 44, 32, 24, 18, 4, 248, 232, 219, 207, 198, 190, 176, 168, 164, 158, 154, 149, 148, 141, 131}

	case wave == 44 || wave == 45:
		return []byte{0, 0, 64, 96, 127, 96, 64, 32, 0, 224, 192, 160, 128, 160, 192, 224}

	default:
		return append(futureBuiltin(40), futureBuiltin(41)...)
	}
}
