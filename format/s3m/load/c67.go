package load

import (
	"bytes"
	"encoding/binary"
	"io"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	c67Samples       = 32
	c67SampleHeaders = 2 + 13*c67Samples
	c67FMNames       = c67SampleHeaders + 16*c67Samples
	c67Patches       = c67FMNames + 13*c67Samples
	c67Orders        = c67Patches + 11*c67Samples
	c67Offsets       = c67Orders + 256
	c67Lengths       = c67Offsets + 4*128
	c67Header        = c67Lengths + 4*128
	c67NoLoop        = 0xfffff
)

func LooksLikeC67(header []byte) bool {
	if len(header) < c67Patches || header[0] < 1 || header[0] > 15 {
		return false
	}

	for slot := range c67Samples {
		if header[2+slot*13+12] != 0 || header[c67FMNames+slot*13+12] != 0 {
			return false
		}

		sample := header[c67SampleHeaders+slot*16:]
		length := binary.LittleEndian.Uint32(sample[4:])
		start := binary.LittleEndian.Uint32(sample[8:])
		end := binary.LittleEndian.Uint32(sample[12:])
		if binary.LittleEndian.Uint32(sample) != 0 || length > c67NoLoop || length > 0 && end < c67NoLoop && (end > length || start > end) {
			return false
		}
	}

	return true
}

func C67(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header [c67Header]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	if !LooksLikeC67(header[:]) {
		return nil, errInvalidModule
	}

	orders := header[c67Orders:c67Offsets]
	for _, order := range orders {
		if order >= 128 && order != 0xff {
			return nil, errInvalidModule
		}
	}

	if end := bytes.IndexByte(orders, 0xff); end >= 0 {
		orders = orders[:end]
	}

	if len(orders) == 0 {
		return nil, errInvalidModule
	}

	var offsets, lengths [128]uint32
	var size uint32
	for number := range offsets {
		offset := binary.LittleEndian.Uint32(header[c67Offsets+4*number:])
		length := binary.LittleEndian.Uint32(header[c67Lengths+4*number:])
		if offset > 0xffffff || length < 3 || length > 4096 {
			return nil, errInvalidModule
		}

		offsets[number], lengths[number] = offset, length
		size = max(size, offset+length)
	}

	packed := make([]byte, size)
	if _, err := io.ReadFull(reader, packed); err != nil {
		return nil, err
	}

	samples := make([]s3mfile.SCRSFull, c67Samples*2)
	var populated bool
	for slot := range c67Samples {
		patch := header[c67Patches+11*slot:][:11]
		if patch[0]&0xf0 != 0 || patch[5]&0xfc != 0 || patch[10]&0xfc != 0 {
			return nil, errInvalidModule
		}

		samples[slot+c67Samples] = composerPatch(header[c67FMNames+13*slot:][:13], patch)
		sample := header[c67SampleHeaders+16*slot:]
		pcm := make([]byte, binary.LittleEndian.Uint32(sample[4:]))
		if _, err := io.ReadFull(reader, pcm); err != nil {
			return nil, err
		}

		populated = populated || len(pcm) != 0 || [11]byte(patch) != [11]byte{}
		start, end := binary.LittleEndian.Uint32(sample[8:]), binary.LittleEndian.Uint32(sample[12:])
		samples[slot] = amfPCM(pcm, header[2+13*slot:][:13], 8287, 64, start, end, false)
	}

	if !populated {
		return nil, errInvalidModule
	}

	data, err := importedSong(orders, int(header[0]), 143, 4, 9, samples, false, features)
	if err != nil {
		return nil, err
	}

	if int(header[1]) < len(orders) {
		data.RestartOrder = index.Order(header[1])
	}

	for number := range 4 {
		data.ChannelSettings[number].InitialPanning = panning.FromMOD(byte(64 + number%2*128))
	}

	for _, sample := range data.Instruments[c67Samples:] {
		sample.Inst.(*instrument.OPL2).ChannelDetune = true
	}

	data.Patterns = make([]song.Pattern, len(offsets))
	for number, start := range offsets {
		pattern, err := c67Pattern(packed[start : start+lengths[number]])
		if err != nil {
			return nil, err
		}

		data.Patterns[number] = pattern
	}

	return data, nil
}

func c67Pattern(input []byte) (song.Pattern, error) {
	fmVolume := [...]byte{8, 16, 24, 32, 40, 44, 48, 52, 54, 56, 58, 60, 61, 62, 63, 64}
	pattern := importedPattern(64, 13)
	for row := 0; row < len(pattern); {
		if len(input) == 0 {
			return nil, io.ErrUnexpectedEOF
		}

		command := input[0]
		input = input[1:]
		if command == 0x60 {
			if row > 0 {
				setCommand(pattern[row-1].(layout.Row), 0, 'C', 0)
			}

			return pattern, nil
		}

		if len(input) == 0 {
			return nil, io.ErrUnexpectedEOF
		}

		if command == 0x40 {
			row += int(input[0])
			input = input[1:]
			continue
		}

		lane := int(command & 0x1f)
		cells := pattern[row].(layout.Row)
		if command > 0x2c || lane >= len(cells) {
			return nil, errInvalidModule
		}

		if command < 0x20 {
			if len(input) < 2 || input[0]&15 >= 12 {
				return nil, errInvalidModule
			}

			pitch := input[0] & 0x7f
			slot := 1 + (input[1] >> 4) + ((input[0] & 0x80) >> 3)
			if lane < 4 {
				pitch += 0x20
			} else {
				slot += c67Samples
			}

			setNote(cells, lane, s3mfile.Note(pitch), slot)
			input = input[1:]
		}

		level := input[0] & 15
		if lane < 4 {
			setVolume(cells, lane, 4+level*4)
		} else {
			setVolume(cells, lane, fmVolume[level])
		}

		input = input[1:]
	}

	return pattern, nil
}
