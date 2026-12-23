package mixing

import "encoding/binary"

type StereoPCM16LE struct{}

func (StereoPCM16LE) MixTo(dst []byte, src []StereoFrame) []byte {
	for _, frame := range src {
		dst = binary.LittleEndian.AppendUint16(dst, uint16(frame[0].ToIntSample(16)))
		dst = binary.LittleEndian.AppendUint16(dst, uint16(frame[1].ToIntSample(16)))
	}

	return dst
}
