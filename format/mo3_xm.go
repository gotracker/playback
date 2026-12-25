package format

import (
	"bytes"
	"slices"

	"github.com/gotracker/playback/format/xm"
	"github.com/gotracker/playback/format/xm/layout"
	"github.com/gotracker/playback/format/xm/panning"
	"github.com/gotracker/playback/format/xm/volume"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

func (music *mo3Music) xm(features []feature.Feature) (song.Data, error) {
	mtm := music.dialect == mo3MTM
	count := len(music.instruments)
	if mtm || count == 0 {
		count = len(music.samples)
	}

	if count > 255 {
		return nil, errMO3
	}

	data := make([]byte, 336)
	copy(data, "Extended Module: ")
	copy(data[17:37], music.name)
	data[37] = 26
	copy(data[38:58], music.tracker)
	mo3LE.PutUint16(data[58:], 0x104)
	mo3LE.PutUint32(data[60:], 276)
	mo3LE.PutUint16(data[64:], uint16(len(music.orders)))
	mo3LE.PutUint16(data[66:], uint16(music.restart))
	data[68] = byte(music.channels)
	mo3LE.PutUint16(data[70:], uint16(len(music.lengths)/2))
	data[72], data[74], data[76], data[78] = byte(count), byte(music.flags&mo3Linear), music.speed, music.tempo
	copy(data[80:], music.orders)
	for number := range len(music.lengths) / 2 {
		cells, err := music.pattern(number)
		if err != nil {
			return nil, err
		}

		start := len(data)
		data = append(data, 9, 0, 0, 0, 0)
		data = mo3LE.AppendUint16(data, uint16(music.rows(number)))
		data = append(data, 0, 0)
		for _, cell := range cells {
			mask := cell.mask
			if mask&mo3Effect != 0 {
				mask |= 16
			}

			data = append(data, 0x80|mask)
			if mask&mo3Note != 0 {
				note := byte(97)
				if cell.note < 96 {
					note = cell.note + 1
					if mtm {
						note++
					}
				}

				data = append(data, note)
			}

			if mask&mo3Instrument != 0 {
				data = append(data, cell.instrument)
			}

			if mask&mo3Volume != 0 {
				data = append(data, cell.volume)
			}

			if mask&mo3Effect != 0 {
				data = append(data, cell.effect, cell.param)
			}
		}

		length := len(data) - start - 9
		if length > 65535 {
			return nil, errMO3
		}

		mo3LE.PutUint16(data[start+7:], uint16(length))
	}

	budget := mo3BankLimit
	for number := range count {
		header := make([]byte, 263)
		mo3LE.PutUint32(header, uint32(len(header)))
		header[29] = 40
		var slots []int
		if mtm || len(music.instruments) == 0 {
			copy(header[4:26], music.samples[number].name)
			slots = []int{number}
		} else {
			slots = music.xmInstrument(header, number)
		}

		header[27] = byte(len(slots))
		data = append(data, header...)
		for _, slot := range slots {
			sample := &music.samples[slot]
			budget -= len(sample.pcm)
			if budget < 0 {
				return nil, errMO3
			}

			data = append(data, sample.xmHeader(mtm)...)
		}

		for _, slot := range slots {
			data = music.samples[slot].xmDeltas(data)
		}
	}

	loaded, err := xm.XM.LoadFromReader(bytes.NewReader(data), features)
	if err != nil || !mtm {
		return loaded, err
	}

	switch result := loaded.(type) {
	case *layout.Song[period.Amiga]:
		mo3MTMPanning(result, music.header[86:])
	case *layout.Song[period.Linear]:
		mo3MTMPanning(result, music.header[86:])
	}

	return loaded, nil
}

func mo3MTMPanning[Pitch period.Period](result *layout.Song[Pitch], values []byte) {
	for number := range result.ChannelSettings {
		result.ChannelSettings[number].InitialPanning = panning.Panning(values[number])
	}

	for _, inst := range result.Instruments {
		if inst != nil {
			if pcm, ok := inst.Inst.(*instrument.PCM[volume.XmVolume, volume.XmVolume, panning.Panning]); ok {
				pcm.Panning.Reset()
			}
		}
	}
}

func (music *mo3Music) xmInstrument(out []byte, number int) []int {
	instrument := music.instruments[number]
	copy(out[4:26], instrument.name)
	var slots []int
	for key := range 96 {
		slot := int(mo3LE.Uint16(instrument.header[6+key*4:]))
		if slot >= len(music.samples) {
			continue
		}

		local := slices.Index(slots, slot)
		if local < 0 {
			local = len(slots)
			slots = append(slots, slot)
		}

		out[33+key] = byte(local)
	}

	for index := range 2 {
		env := instrument.header[484+index*106:]
		count := min(env[1], 12)
		out[225+index] = count
		out[227+3*index], out[228+3*index], out[229+3*index] = env[2], env[4], env[5]
		out[233+index] = env[0] & 7
		copy(out[129+48*index:], env[6:6+int(count)*4])
	}

	copy(out[235:241], instrument.header[802:808])
	return slots
}

func (sample *mo3Sample) xmHeader(mtm bool) []byte {
	header := make([]byte, 40)
	stride := uint32(sample.width() * sample.channels())
	mo3LE.PutUint32(header, uint32(len(sample.pcm)))
	start := min(sample.frames, mo3LE.Uint32(sample.header[12:]))
	end := min(sample.frames, mo3LE.Uint32(sample.header[16:]))
	if start < end && sample.flags&mo3Loop != 0 {
		mo3LE.PutUint32(header[4:], start*stride)
		mo3LE.PutUint32(header[8:], (end-start)*stride)
		header[14] = 1
		if sample.flags&mo3PingPong != 0 {
			header[14] = 2
		}
	}

	header[12], header[13], header[16] = min(sample.header[5], 64), sample.header[0], sample.header[4]
	if !mtm {
		header[13] -= 128
	}

	header[14] |= byte((sample.flags&mo3Wide)<<4 | (sample.flags&mo3Stereo)>>5)
	header[15] = 128
	if pan := mo3LE.Uint16(sample.header[6:]); pan <= 256 && !mtm {
		header[15] = byte(min(pan, 255))
	}

	copy(header[18:], sample.name)
	return header
}

func (sample *mo3Sample) xmDeltas(data []byte) []byte {
	width := sample.width()
	for channel := range sample.channels() {
		var previous uint16
		for frame := range int(sample.frames) {
			pos := (channel*int(sample.frames) + frame) * width
			value := uint16(sample.pcm[pos])
			if width == 2 {
				value = mo3LE.Uint16(sample.pcm[pos:])
				data = mo3LE.AppendUint16(data, value-previous)
			} else {
				data = append(data, byte(value-previous))
			}

			previous = value
		}
	}

	return data
}
