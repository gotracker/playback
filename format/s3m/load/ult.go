package load

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/channel"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	ultRows        = 64
	ultMaxChannels = 32
	ultWide        = 4
	ultLoop        = 8
	ultPingPong    = 16
)

func ULT(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [48]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	version := header[14]
	if string(header[:14]) != "MAS_UTrack_V00" || version < '1' || version > '4' {
		return nil, errInvalidModule
	}

	body, err := amfBody(reader)
	if err != nil {
		return nil, err
	}

	buf := bytes.NewBuffer(body)
	buf.Next(int(header[47]) * 32)
	slots, err := buf.ReadByte()
	if err != nil {
		return nil, err
	}

	width := 64
	if version == '4' {
		width = 66
	}

	bank := buf.Next(width * int(slots))
	orders := buf.Next(256)
	counts := buf.Next(2)
	if len(counts) != 2 {
		return nil, io.ErrUnexpectedEOF
	}

	channels, count := int(counts[0])+1, int(counts[1])+1
	if channels > ultMaxChannels {
		return nil, errInvalidModule
	}

	if stop := bytes.IndexByte(orders, 0xff); stop >= 0 {
		orders = orders[:stop]
	}

	if len(orders) == 0 {
		return nil, errInvalidModule
	}

	for _, order := range orders {
		if order != byte(index.NextPattern) && int(order) >= count {
			return nil, errInvalidModule
		}
	}

	var pans []byte
	if version >= '3' {
		pans = buf.Next(channels)
		if len(pans) != channels {
			return nil, io.ErrUnexpectedEOF
		}
	}

	if buf.Len() < channels*count*7 {
		return nil, io.ErrUnexpectedEOF
	}

	patterns := make([]song.Pattern, count)
	for number := range patterns {
		patterns[number] = importedPattern(ultRows, channels)
	}

	for lane := range channels {
		for _, pattern := range patterns {
			if err := ultTrack(buf, pattern, lane, version); err != nil {
				return nil, err
			}
		}
	}

	samples := make([]s3mfile.SCRSFull, slots)
	for slot := range samples {
		info := bank[slot*width:][:width]
		samples[slot], err = ultSample(buf, info)
		if err != nil {
			return nil, err
		}
	}

	data, err := importedSong(orders, 6, 125, channels, 0, samples, true, features)
	if err != nil {
		return nil, err
	}

	data.Name, data.Patterns = dsmText(header[15:47]), patterns
	for lane := range data.ChannelSettings {
		position := byte(64 + 128*(lane&1))
		if pans != nil {
			position = (pans[lane]&15)*16 + 8
		}

		data.ChannelSettings[lane].InitialPanning = panning.FromMOD(position)
	}

	for slot := range samples {
		if bank[slot*width+61]&ultPingPong != 0 {
			ptmPingPong(data, slot)
		}
	}

	return data, nil
}

func ultSample(buf *bytes.Buffer, header []byte) (s3mfile.SCRSFull, error) {
	word, long := binary.LittleEndian.Uint16, binary.LittleEndian.Uint32
	first, last := long(header[52:]), long(header[56:])
	if last < first {
		return s3mfile.SCRSFull{}, errInvalidModule
	}

	flags := header[61]
	wide := flags&ultWide != 0
	size := uint64(last - first)
	var start, end uint32
	if flags&ultLoop != 0 {
		start, end = long(header[44:]), long(header[48:])
	}

	if wide {
		size *= 2
		start /= 2
		end /= 2
	}

	if size > uint64(buf.Len()) {
		return s3mfile.SCRSFull{}, io.ErrUnexpectedEOF
	}

	speed := uint16(8363)
	if len(header) == 66 {
		speed = word(header[62:])
	}

	fine := int16(word(header[len(header)-2:]))
	rate := uint32(math.Round(2 * float64(speed) * math.Exp2(float64(fine)/(12*32768))))
	level := byte((int(header[60]) + 2) / 4)
	sample := amfPCM(buf.Next(int(size)), bytes.TrimRight(header[:32], " "), rate, level, start, end, wide)
	copy(sample.Head.Filename[:], bytes.TrimRight(header[32:44], " "))
	return sample, nil
}

func ultTrack(buf *bytes.Buffer, pattern song.Pattern, lane int, version byte) error {
	var scratch [ultMaxChannels]channel.Data
	for number := 0; number < ultRows; {
		repeat := 1
		if buf.Len() >= 2 && buf.Bytes()[0] == 0xfc {
			repeat = int(buf.Next(2)[1])
		}

		event := buf.Next(5)
		if len(event) != 5 {
			return io.ErrUnexpectedEOF
		}

		if repeat < 1 || repeat > ultRows-number {
			return errInvalidModule
		}

		scratch[lane] = channel.Data{}
		cell := ultEvent(scratch[:], lane, event, version)
		for range repeat {
			cell.store(pattern, number, lane)
			number++
		}
	}

	return nil
}
