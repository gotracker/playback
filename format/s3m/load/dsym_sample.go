package load

import (
	"bytes"
	"encoding/binary"
	"io"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
)

func dsymSample(buf *bytes.Buffer, flags byte, length, budget int) (s3mfile.SCRSFull, error) {
	var empty s3mfile.SCRSFull
	nameLength := int(flags & 63)
	name := buf.Next(nameLength)
	if len(name) != nameLength {
		return empty, io.ErrUnexpectedEOF
	}

	if flags&0x80 != 0 {
		return amfPCM(nil, name, 8363, 64, 0, 0, false), nil
	}

	header := buf.Next(8)
	if len(header) != 8 {
		return empty, io.ErrUnexpectedEOF
	}

	start, span := dsymUint24(header)*2, dsymUint24(header[3:])*2
	var end int
	if span > 2 && start < length {
		end = min(length, start+span)
	}

	rate := musMODRate(header[7])
	if length == 0 {
		return amfPCM(nil, name, rate, header[6], 0, 0, false), nil
	}

	packing, err := buf.ReadByte()
	if err != nil {
		return empty, err
	}

	wide := packing == 0 || packing == 3 || packing == 5
	if length > budget || wide && length*2 > budget {
		return empty, errInvalidModule
	}

	var pcm []byte
	switch packing {
	case 0, 2, 3:
		size := length
		if packing == 3 {
			size *= 2
		}

		if size > buf.Len() {
			return empty, io.ErrUnexpectedEOF
		}

		pcm = buf.Next(size)
	case 1:
		pcm, err = dsymLZW(buf, length)
		if err != nil {
			return empty, err
		}

		for position := 1; position < length; position++ {
			pcm[position] += pcm[position-1]
		}
	case 4, 5:
		pcm, err = dsymSigma(buf, length)
		if err != nil {
			return empty, err
		}

		if packing == 4 {
			for position := range pcm {
				pcm[position] ^= 0x80
			}
		}
	default:
		return empty, errInvalidModule
	}

	if packing == 0 || packing == 5 {
		pcm = dsymLogPCM(pcm, packing == 5)
	}

	return amfPCM(pcm, name, rate, header[6], uint32(start), uint32(end), wide), nil
}

func dsymLogPCM(raw []byte, sigma bool) []byte {
	const bias = 132
	pcm := make([]byte, len(raw)*2)
	for position, value := range raw {
		if !sigma {
			value = value<<7 | ^value>>1
		} else if value&0x80 != 0 {
			value ^= 0x7f
		}

		code := ^value
		magnitude := (bias+int(code&15)*8)<<((code>>4)&7) - bias
		if code&0x80 != 0 {
			magnitude = -magnitude
		}

		binary.LittleEndian.PutUint16(pcm[position*2:], uint16(magnitude))
	}

	return pcm
}
