package load

import (
	"encoding/binary"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
)

func galaxyEnvelope(flags, points, sustain, start, end byte) itfile.Envelope {
	const (
		enabledFlag = 1
		sustainFlag = 2
		loopFlag    = 4
		maxPoints   = 10
	)
	env := itfile.Envelope{Count: min(points, maxPoints)}
	if flags&enabledFlag != 0 && env.Count > 0 {
		env.Flags |= itfile.EnvelopeFlagEnvelopeOn
	}

	if flags&sustainFlag != 0 && sustain < env.Count {
		env.Flags |= itfile.EnvelopeFlagSustainLoopOn
		env.SustainLoopBegin, env.SustainLoopEnd = sustain, sustain
	}

	if flags&loopFlag != 0 && start <= end && end < env.Count {
		env.Flags |= itfile.EnvelopeFlagLoopOn
		env.LoopBegin, env.LoopEnd = start, end
	}

	return env
}

func galaxyAMFFEnvelope(data []byte, pan bool) itfile.Envelope {
	var shift uint
	points := data[5:35]
	var center int8
	if pan {
		shift, points, center = 4, data[35:], 32
	}

	nibble := func(index int) byte { return data[index] >> shift & 15 }
	env := galaxyEnvelope(nibble(0), nibble(1), nibble(2), nibble(3), nibble(4))
	for index := range int(env.Count) {
		point := points[index*3:]
		env.NodePoints[index] = itfile.NodePoint24{
			Tick: binary.LittleEndian.Uint16(point) >> 4,
			Y:    int8(min(point[2], 64)) - center,
		}
	}

	return env
}

func galaxyAMEnvelope(data []byte, scale, offset int) itfile.Envelope {
	if data[2] == 0xff || data[2] == 0 {
		return itfile.Envelope{}
	}

	env := galaxyEnvelope(data[0], data[2]+1, data[3], data[4], data[5])
	for index := range int(env.Count) {
		point := data[6+index*4:]
		value := int(int16(binary.LittleEndian.Uint16(point[2:]))) + offset
		value = min(max((value+scale/2)/scale, 0), 64)
		if offset != 0 {
			value -= 32
		}

		env.NodePoints[index] = itfile.NodePoint24{Tick: binary.LittleEndian.Uint16(point) >> 4, Y: int8(value)}
	}

	return env
}
