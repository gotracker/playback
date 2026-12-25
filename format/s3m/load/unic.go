package load

import (
	"bytes"
	"encoding/binary"
	"io"

	modfile "github.com/gotracker/goaudiofile/music/tracked/mod"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	unicNameSize     = 20
	unicSampleSize   = 30
	unicPatternLimit = 128
	unicSpareOrders  = 2
	unicMinNotes     = 16
)

func unicNameValid(name []byte) bool {
	for _, value := range name {
		if value != 0 && int8(value) < ' ' {
			return false
		}
	}

	return true
}

func unicHeader(header []byte, samples *[31]modfile.InstrumentHeader) (int, byte) {
	if len(header) < packedMODHeaderSize {
		return 0, 0
	}

	switch string(header[packedMODMagic:packedMODHeaderSize]) {
	case "UNIC", "M.K.", "\x00\x00\x00\x00":
	default:
		return 0, 0
	}

	if !unicNameValid(header[:unicNameSize]) {
		return 0, 0
	}

	var totalWords int
	var lastSample byte
	for slot := range 31 {
		raw := header[unicNameSize+slot*unicSampleSize:]
		fine := int16(binary.BigEndian.Uint16(raw[20:]))
		length := binary.BigEndian.Uint16(raw[22:])
		start := binary.BigEndian.Uint16(raw[26:])
		span := binary.BigEndian.Uint16(raw[28:])
		if !unicNameValid(raw[:unicNameSize]) || fine < -42 || fine > 8 || raw[24] != 0 || raw[25] > 64 {
			return 0, 0
		}

		if (length|start|span)&0x8000 != 0 {
			return 0, 0
		}

		if length == 0 {
			if start != 0 || span > 1 || fine != 0 {
				return 0, 0
			}
		} else {
			if start+span > length {
				return 0, 0
			}

			lastSample = byte(slot + 1)
			totalWords += int(length)
		}

		if samples == nil {
			continue
		}

		doubledEnd := 2*int(start) + int(span)
		if span > 1 && start > 0 && doubledEnd >= int(length)-1 && doubledEnd <= int(length) {
			start *= 2
		}

		sample := &samples[slot]
		copy(sample.Name[:], bytes.TrimRight(raw[:unicNameSize], " \x00"))
		sample.Len = packedMODWords(length)
		sample.FineTune = byte(-fine) & 15
		sample.Volume = raw[25]
		sample.LoopStart = packedMODWords(start)
		sample.LoopEnd = packedMODWords(max(1, span))
	}

	if totalWords < 128 {
		return 0, 0
	}

	return packedMODPatternCount(header, unicPatternLimit, unicSpareOrders), lastSample
}

func LooksLikeUNIC(header []byte) bool {
	patterns, _ := unicHeader(header, nil)
	return patterns != 0
}

func UNIC(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [packedMODHeaderSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	var samples [31]modfile.InstrumentHeader
	patterns, lastSample := unicHeader(header[:], &samples)
	if patterns == 0 {
		return nil, errInvalidModule
	}

	source := newPackedMOD(header[:], patterns)
	source.Head.Instrument = samples
	copy(source.Head.Name[:], bytes.TrimRight(header[:unicNameSize], " \x00"))

	var notes int
	var hasInstrument bool
	decode := func(raw []byte) (modfile.Channel, bool) {
		note := raw[0] & 0x3f
		instrument := raw[0]>>2&0x30 | raw[1]>>4
		effect, param := raw[1]&15, raw[2]
		if raw[0] > 0x74 || note > 36 || instrument > lastSample {
			return modfile.Channel{}, false
		}

		if effect == 0x0b && param > 127 || effect == 0x0c && param > 80 || effect == 0x0d && param > 0x40 {
			return modfile.Channel{}, false
		}

		if note != 0 {
			notes++
		}

		hasInstrument = hasInstrument || instrument != 0
		return packedMODCell(note, instrument, effect, param), true
	}

	if err := readPackedMODPatterns(reader, source, 3, decode); err != nil {
		return nil, err
	}

	if notes < unicMinNotes || !hasInstrument {
		return nil, errInvalidModule
	}

	if err := readPackedMODSamples(reader, source); err != nil {
		return nil, err
	}

	var extra [1]byte
	if _, err := io.ReadFull(reader, extra[:]); err != io.EOF {
		if err != nil {
			return nil, err
		}

		return nil, errInvalidModule
	}

	return convertFixedPanMOD(source, features, false)
}
