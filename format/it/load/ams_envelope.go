package load

import (
	"encoding/binary"
	"errors"

	"github.com/gotracker/playback/voice/envelope"
)

const (
	amsEnvLoop    = 1
	amsEnvSustain = 2
	amsEnvEnabled = 4
	amsEnvBreak   = 1 << 9
	amsEnvMax     = 64
)

type amsEnvelope struct {
	sustain, start, end byte
	points              []byte
}

func (curve *amsEnvelope) read(src *amsReader) error {
	src.u8()
	curve.sustain, curve.start, curve.end = src.u8(), src.u8(), src.u8()
	count := int(src.u8())
	if count > amsEnvMax {
		return errors.New("AMS2: too many envelope points")
	}

	curve.points = src.take(3 * count)
	return src.err
}

func amsCurve[T any](curve amsEnvelope, flags uint16, lane int, scale func(byte) T) envelope.Envelope[T] {
	mode := flags >> (lane * 3)
	var out envelope.Envelope[T]
	if count := len(curve.points) / 3; count > 1 {
		out.Enabled = mode&amsEnvEnabled != 0
		out.Values = make([]envelope.Point[T], count)
		var position int
		for index := range out.Values {
			point := curve.points[3*index:]
			if index > 0 {
				position += max(1, int(binary.LittleEndian.Uint16(point)&0x1ff))
			}

			out.Values[index] = envelope.Point[T]{Pos: position, Y: scale(point[2])}
		}

		out.NormalizeTicks(false)
	}

	loop, sustain := mode&amsEnvLoop != 0, mode&amsEnvSustain != 0
	breakOnRelease := loop && !sustain && flags&(amsEnvBreak<<lane) != 0
	out.Loop = out.NodeLoop(loop && !breakOnRelease, curve.start, curve.end, true)
	if breakOnRelease {
		out.Sustain = out.NodeLoop(true, curve.start, curve.end, true)
	} else {
		out.Sustain = out.NodeLoop(sustain, curve.sustain, curve.sustain, true)
	}

	return out
}
