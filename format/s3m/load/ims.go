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
	imsNameSize    = 20
	imsSampleSize  = 30
	imsCellSize    = 3
	imsPatternSize = 64 * packedMODChannels * imsCellSize
)

func imsHeader(header []byte, samples *[31]modfile.InstrumentHeader) int {
	if len(header) < packedMODHeaderSize || !unicNameValid(header[:imsNameSize]) {
		return 0
	}

	count := header[packedMODOrders]
	if count == 0 || count > 128 || header[packedMODOrders+1] > count {
		return 0
	}

	offset := binary.BigEndian.Uint32(header[packedMODMagic:])
	if offset <= packedMODHeaderSize || offset > packedMODHeaderSize+128*imsPatternSize {
		return 0
	}

	patternBytes := int(offset) - packedMODHeaderSize
	if patternBytes%imsPatternSize != 0 {
		return 0
	}

	patterns := patternBytes / imsPatternSize
	for _, order := range header[packedMODOrders+2 : packedMODMagic] {
		if int(order) >= patterns {
			return 0
		}
	}

	var hasSamples bool
	for slot := range 31 {
		raw := header[imsNameSize+slot*imsSampleSize:]
		length := binary.BigEndian.Uint16(raw[22:])
		start := binary.BigEndian.Uint16(raw[26:])
		span := binary.BigEndian.Uint16(raw[28:])
		if length > 0x8000 || raw[24] != 0 || raw[25] > 64 || int(start) > 2*int(length) {
			return 0
		}

		if span > 1 && int(start)+2*int(span) > 2*int(length) {
			return 0
		}

		if length == 1 {
			length = 0
		}

		hasSamples = hasSamples || length != 0
		if samples != nil {
			sample := &samples[slot]
			copy(sample.Name[:], bytes.TrimRight(raw[:22], " \x00"))
			sample.Len = packedMODWords(length)
			sample.Volume = raw[25]
			sample.LoopStart = packedMODWords(start)
			sample.LoopEnd = packedMODWords(max(1, span))
		}
	}

	if !hasSamples {
		return 0
	}

	return patterns
}

func LooksLikeIMS(header []byte) bool {
	return imsHeader(header, nil) != 0
}

func imsCell(raw []byte) (modfile.Channel, bool) {
	note := raw[0] & 0x3f
	sample := (raw[0]&0xc0)>>2 | raw[1]>>4
	if sample > 31 || note >= 48 && note != 63 {
		return modfile.Channel{}, false
	}

	var period uint16
	switch {
	case note < 12:
		period = 2 * packedMODPeriods[note+1]
	case note < 48:
		period = packedMODPeriods[note-11]
	}

	return modfile.Channel{sample&0x10 | byte(period>>8), byte(period), raw[1], raw[2]}, true
}

func IMS(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [packedMODHeaderSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	var samples [31]modfile.InstrumentHeader
	patterns := imsHeader(header[:], &samples)
	if patterns == 0 {
		return nil, errInvalidModule
	}

	source := newPackedMOD(header[:], patterns)
	copy(source.Head.Sig[:], "4CHN")
	copy(source.Head.Name[:], bytes.TrimRight(header[:imsNameSize], " \x00"))
	source.Head.RestartPos = header[packedMODOrders+1]
	source.Head.Instrument = samples
	if err := readPackedMODPatterns(reader, source, imsCellSize, imsCell); err != nil {
		return nil, err
	}

	if err := readPackedMODSamples(reader, source); err != nil {
		return nil, err
	}

	return convertMOD(source, features)
}
