package common

type vorbisBits struct {
	data   []byte
	offset int
}

func (stream *vorbisBits) read(count int) int {
	if stream.offset+count > len(stream.data)*8 {
		stream.offset = len(stream.data)*8 + 1
		return 0
	}

	var value int
	for bit := range count {
		value |= int(stream.data[stream.offset/8]>>(stream.offset%8)&1) << bit
		stream.offset++
	}

	return value
}
