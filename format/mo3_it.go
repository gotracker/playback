package format

import (
	"bytes"

	"github.com/gotracker/playback/format/it"
	"github.com/gotracker/playback/format/it/layout"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

func (music *mo3Music) it(features []feature.Feature) (song.Data, error) {
	if len(music.samples) > 255 {
		return nil, errMO3
	}

	flags := uint16(1)
	var instruments int
	if music.flags&mo3Instruments != 0 {
		instruments = len(music.instruments)
		flags |= 4
	}

	if music.flags&mo3Linear != 0 {
		flags |= 8
	}

	if music.flags&0x800 == 0 {
		flags |= 16
	}

	if music.flags&0x400 == 0 {
		flags |= 32
	}

	if music.flags&0x200000 != 0 {
		flags |= 0x1000
	}

	patterns := len(music.lengths) / 2
	pointers := 192 + len(music.orders)
	data := make([]byte, pointers+4*(instruments+len(music.samples)+patterns))
	copy(data, "IMPM")
	copy(data[4:30], music.name)
	for number, value := range []int{len(music.orders), instruments, len(music.samples), patterns, 0x214, 0x214, int(flags)} {
		mo3LE.PutUint16(data[32+number*2:], uint16(value))
	}

	if len(music.tracker) >= 4 {
		copy(data[40:42], music.tracker)
		mo3LE.PutUint16(data[42:], max(0x200, mo3LE.Uint16(music.tracker[2:])))
	}

	data[48], data[49], data[50], data[51] = min(music.header[19], 128), music.preamp(), music.speed, music.tempo
	data[52] = music.header[20]
	for lane := range 64 {
		data[64+lane] = 0xff
		if lane < music.channels {
			pan := music.header[86+lane]
			data[64+lane] = byte((int(pan) + 2) / 4)
			if pan == 127 {
				data[64+lane] = 100
			}

			data[128+lane] = min(music.header[22+lane], 64)
		}
	}

	copy(data[192:], music.orders)
	budget := mo3BankLimit
	for number := range instruments {
		mo3LE.PutUint32(data[pointers:], uint32(len(data)))
		pointers += 4
		header := music.itInstrument(number, &budget)
		if budget < 0 {
			return nil, errMO3
		}

		data = append(data, header...)
	}

	bank := len(data)
	for number := range music.samples {
		mo3LE.PutUint32(data[pointers:], uint32(len(data)))
		pointers += 4
		data = append(data, music.samples[number].itHeader(music)...)
	}

	for number := range patterns {
		cells, err := music.pattern(number)
		if err != nil {
			return nil, err
		}

		start := len(data)
		mo3LE.PutUint32(data[pointers:], uint32(start))
		pointers += 4
		data = append(data, make([]byte, 8)...)
		mo3LE.PutUint16(data[start+2:], uint16(music.rows(number)))
		for row := range music.rows(number) {
			for lane := range music.channels {
				cell := cells[row*music.channels+lane]
				if cell.mask == 0 && !(row == 0 && lane == music.channels-1) {
					continue
				}

				data = append(data, byte(0x81+lane), cell.mask)
				if cell.mask&mo3Note != 0 {
					data = append(data, cell.note)
				}

				if cell.mask&mo3Instrument != 0 {
					data = append(data, cell.instrument)
				}

				if cell.mask&mo3Volume != 0 {
					data = append(data, cell.volume)
				}

				if cell.mask&mo3Effect != 0 {
					data = append(data, cell.effect, cell.param)
				}
			}

			data = append(data, 0)
		}

		length := len(data) - start - 8
		if length > 65535 {
			return nil, errMO3
		}

		mo3LE.PutUint16(data[start:], uint16(length))
	}

	for number := range music.samples {
		mo3LE.PutUint32(data[bank+80*number+72:], uint32(len(data)))
		data = append(data, music.samples[number].pcm...)
	}

	loaded, err := it.IT.LoadFromReader(bytes.NewReader(data), features)
	if err != nil {
		return nil, err
	}

	switch result := loaded.(type) {
	case *layout.Song[period.Hertz]:
		result.RestartOrder = index.Order(music.restart)
	case *layout.Song[period.Amiga]:
		result.RestartOrder = index.Order(music.restart)
	}

	return loaded, nil
}

func (music *mo3Music) itInstrument(number int, budget *int) []byte {
	inst := music.instruments[number]
	source := inst.header
	out := make([]byte, 554)
	copy(out, "IMPI")
	copy(out[4:16], inst.filename)
	out[17], out[18], out[19] = source[815], source[818], source[819]
	mo3LE.PutUint16(out[20:], mo3LE.Uint16(source[806:])/32)
	out[22], out[23], out[24] = source[816], source[817], min(source[812], 128)
	out[25] = 0x80
	if pan := mo3LE.Uint16(source[813:]); pan <= 256 {
		out[25] = byte(pan / 4)
	}

	out[26] = byte(min(100, mo3LE.Uint16(source[820:])))
	out[27] = byte(min(256, mo3LE.Uint16(source[822:])) / 4)
	mo3LE.PutUint16(out[28:], 0x214)
	copy(out[32:58], inst.name)
	out[58], out[59] = source[824], source[825]
	var used [256]bool
	for key := range 120 {
		entry := source[4+key*4:]
		slot := int(mo3LE.Uint16(entry[2:]))
		out[64+key*2] = entry[0]
		if slot >= len(music.samples) {
			continue
		}

		out[65+key*2] = byte(slot + 1)
		if !used[slot] {
			used[slot] = true
			out[30]++
			*budget -= len(music.samples[slot].pcm)
		}
	}

	for env := range 3 {
		input := source[484+106*env:]
		target := out[304+82*env:]
		target[0] = input[0]&1 | (input[0]&2)<<1 | (input[0]&4)>>1 | (input[0]&0x20)>>2 | (input[0]&0x10)<<3
		target[1] = min(input[1], 25)
		target[2], target[3], target[4], target[5] = input[4], input[5], input[2], input[3]
		for node := range int(target[1]) {
			point := input[6+4*node:]
			value := int(int16(mo3LE.Uint16(point[2:])))
			if env == 2 {
				value >>= 5
			}

			value = max(0, min(value, 64))
			if env != 0 {
				value -= 32
			}

			target[6+3*node] = byte(value)
			copy(target[7+3*node:], point[:2])
		}
	}

	return out
}

func (sample *mo3Sample) itHeader(music *mo3Music) []byte {
	header := make([]byte, 80)
	copy(header, "IMPS")
	copy(header[4:16], sample.filename)
	header[17], header[19] = min(sample.header[26], 64), min(sample.header[5], 64)
	flags := sample.flags
	header[18] = byte((flags&mo3Wide)<<1 | (flags&mo3Stereo)>>8 | flags&mo3Loop | (flags&mo3PingPong)<<1 | (flags&0x100)>>3 | (flags&0x200)>>2)
	if sample.frames != 0 {
		header[18] |= 1
	}

	copy(header[20:46], sample.name)
	header[46] = 1
	if pan := mo3LE.Uint16(sample.header[6:]); pan <= 256 {
		header[47] = 0x80 | byte(pan/4)
	}

	mo3LE.PutUint32(header[48:], sample.frames)
	copy(header[52:60], sample.header[12:20])
	mo3LE.PutUint32(header[60:], sample.frequency(music))
	copy(header[64:72], sample.header[27:35])
	header[76], header[77], header[78], header[79] = sample.header[25], sample.header[24], sample.header[23], sample.header[22]
	return header
}
