package load

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	mixVolume "github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice/loop"
)

func psmSampleBank(samples []s3mfile.SCRSFull) []s3mfile.SCRSFull {
	for len(samples) != 0 && samples[len(samples)-1].Ancillary == nil {
		samples = samples[:len(samples)-1]
	}

	for slot := range samples {
		if samples[slot].Ancillary == nil {
			samples[slot].Ancillary = &s3mfile.SCRSNoneHeader{}
		}
	}

	return samples
}

func PSM16(reader io.Reader, features []feature.Feature) (song.Data, error) {
	const (
		headerSize = 146
		sampleSize = 64
	)
	var head [headerSize]byte
	if _, err := io.ReadFull(reader, head[:]); err != nil {
		return nil, err
	}

	if string(head[:4]) != "PSM\xfe" || head[63] != 0x1a || head[64]&3 != 0 || head[65] != 0x10 && head[65] != 1 || head[66] != 0 {
		return nil, errInvalidModule
	}

	word, long := binary.LittleEndian.Uint16, binary.LittleEndian.Uint32
	orderCount, patternCount, sampleCount := int(word(head[72:])), int(word(head[74:])), int(word(head[76:]))
	channels := int(max(word(head[78:]), word(head[80:])))
	if channels == 0 || channels > 32 || orderCount == 0 || orderCount > 255 || patternCount == 0 || patternCount > 255 || sampleCount > 255 {
		return nil, errInvalidModule
	}

	input, err := dsmRead(reader)
	if err != nil {
		return nil, err
	}

	section := func(offset uint32, tag string, size int) ([]byte, error) {
		if offset < headerSize+4 || offset-headerSize > uint32(len(input)) {
			return nil, errInvalidModule
		}

		start := int(offset) - headerSize
		if string(input[start-4:start]) != tag || size > len(input)-start {
			return nil, errInvalidModule
		}

		return input[start:], nil
	}

	orders, err := section(long(head[82:]), "PORD", orderCount)
	if err != nil {
		return nil, err
	}

	orders = orders[:orderCount]
	for _, order := range orders {
		if order < byte(index.NextPattern) && int(order) >= patternCount {
			return nil, errInvalidModule
		}
	}

	var pans []byte
	if offset := long(head[86:]); offset != 0 {
		pans, err = section(offset, "PPAN", channels)
		if err != nil {
			return nil, err
		}
	}

	packed, err := section(long(head[90:]), "PPAT", 4)
	if err != nil {
		return nil, err
	}

	if size := long(head[102:]); size != 0 {
		if size > uint32(len(packed)) {
			return nil, io.ErrUnexpectedEOF
		}

		packed = packed[:size]
	}

	patterns := make([]song.Pattern, patternCount)
	for number := range patterns {
		if len(packed) < 4 {
			return nil, io.ErrUnexpectedEOF
		}

		size, rows := int(word(packed)), int(packed[2])
		if size < 4 || size > len(packed) || rows == 0 || rows > 64 || packed[3] > 32 {
			return nil, errInvalidModule
		}

		pattern := importedPattern(rows, channels)
		if err := psmOld.events(pattern, packed[4:size]); err != nil {
			return nil, err
		}

		patterns[number] = pattern
		packed = packed[min(len(packed), (size+15)&^15):]
	}

	var headers []byte
	if sampleCount != 0 {
		headers, err = section(long(head[94:]), "PSAH", sampleCount*sampleSize)
		if err != nil {
			return nil, err
		}
	}

	samples := make([]s3mfile.SCRSFull, 255)
	var pingPong [255]bool
	budget := uint32(dsmMaxBytes)
	for slot := range sampleCount {
		info := headers[slot*sampleSize : (slot+1)*sampleSize]
		number := int(word(info[45:])) - 1
		if number < 0 || number >= len(samples) || samples[number].Ancillary != nil {
			return nil, errInvalidModule
		}

		offset, size := long(info[37:]), long(info[48:])
		var payload []byte
		if size != 0 {
			if offset < headerSize || size > budget || uint64(offset-headerSize)+uint64(size) > uint64(len(input)) {
				return nil, errInvalidModule
			}

			start := offset - headerSize
			payload = bytes.Clone(input[start : start+size])
			budget -= size
		}

		flags := info[47]
		encoding := uint16(dsmSigned)
		if flags&8 != 0 {
			encoding = 0
		} else if flags&0x10 != 0 || flags&0x7f == 0 {
			encoding = dsmDelta
		}

		if flags&4 != 0 {
			if size%2 != 0 {
				return nil, errInvalidModule
			}

			encoding |= dsmWide
			size /= 2
		}

		if flags&0x80 != 0 {
			encoding |= dsmLoop
			pingPong[number] = flags&0x20 != 0
		}

		transpose := int(info[60]^8) - 0x78
		rate := uint32(math.Round(float64(word(info[62:])) * math.Exp2(float64(transpose)/(12*16))))
		sample, err := dsmPCM(payload, info[13:37], size, long(info[52:]), long(info[56:]), rate, info[61], encoding)
		if err != nil {
			return nil, err
		}

		copy(sample.Head.Filename[:], info[:12])
		samples[number] = sample
	}

	data, err := importedSong(orders, int(head[67]), int(head[68]), channels, 0, psmSampleBank(samples), true, features)
	if err != nil {
		return nil, err
	}

	data.Name, data.Patterns = dsmText(head[4:63]), patterns
	if gain := head[69]; gain != 0 {
		if gain == 255 {
			gain = 48
		}

		data.MixingVolume = volume.FineVolume(min(gain, 127))
		data.SampleMix.PreAmp = mixVolume.Volume(gain) / 128
	}

	if pans != nil {
		for number := range channels {
			data.ChannelSettings[number].InitialPanning = panning.Panning(15 - pans[number]&15)
		}
	}

	for number, inst := range data.Instruments {
		if !pingPong[number] {
			continue
		}

		pcm := inst.Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
		if repeat, ok := pcm.SustainLoop.(*loop.Normal); ok {
			pcm.SustainLoop = &loop.PingPong{Settings: repeat.Settings}
		}
	}

	return data, nil
}
