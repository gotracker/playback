package load

import (
	"bytes"
	"encoding/binary"
	"io"
	"math/bits"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/index"
	mixVolume "github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

const (
	dsmMaxBytes = 64 << 20
	dsmRows     = 64
	dsmLoop     = 0x01
	dsmSigned   = 0x02
	dsmWide     = 0x04
	dsmDelta    = 0x40
)

func dsmPCM(input []byte, name []byte, frames, start, end, rate uint32, level byte, flags uint16) (s3mfile.SCRSFull, error) {
	var sample s3mfile.SCRSFull
	width := 1
	if flags&dsmWide != 0 {
		width = 2
	}

	if uint64(frames) > uint64(len(input)/width) {
		return sample, io.ErrUnexpectedEOF
	}

	split := func(value uint32) s3mfile.HiLo32 {
		return s3mfile.HiLo32{Lo: uint16(value), Hi: uint16(value >> 16)}
	}

	header := &s3mfile.SCRSDigiplayerHeader{
		Length: split(frames), LoopBegin: split(start), LoopEnd: split(end),
		C2Spd: split(rate), Volume: s3mfile.Volume(min(level, 64)),
	}
	copy(header.SampleName[:], dsmText(name))
	if flags&dsmLoop != 0 {
		header.Flags |= s3mfile.SCRSFlagsLooped
	}

	if width == 2 {
		header.Flags |= s3mfile.SCRSFlags16Bit
	}

	sample.Head.Type, sample.Ancillary = s3mfile.SCRSTypeDigiplayer, header
	size := int(frames) * width
	sample.Sample = input[:size:size]
	switch {
	case flags&dsmDelta != 0 && width == 2:
		var value uint16
		for offset := 0; offset < size; offset += 2 {
			value += binary.LittleEndian.Uint16(input[offset:])
			binary.LittleEndian.PutUint16(input[offset:], value)
		}
	case flags&dsmDelta != 0:
		for offset := 1; offset < size; offset++ {
			input[offset] += input[offset-1]
		}
	case flags&dsmSigned == 0:
		for offset := width - 1; offset < size; offset += width {
			input[offset] ^= 0x80
		}
	}

	return sample, nil
}

func dsmText(raw []byte) string {
	text, _, _ := bytes.Cut(raw, []byte{0})
	return string(bytes.TrimRight(text, " "))
}

func dsmRead(reader io.Reader) ([]byte, error) {
	input, err := io.ReadAll(io.LimitReader(reader, dsmMaxBytes+1))
	if err != nil {
		return nil, err
	}

	if len(input) > dsmMaxBytes {
		return nil, errInvalidModule
	}

	return input, nil
}

func dsmReadSized(reader io.Reader, size uint32) ([]byte, error) {
	if size == 0 || size > dsmMaxBytes {
		return nil, errInvalidModule
	}

	input, err := io.ReadAll(io.LimitReader(reader, int64(size)))
	if err != nil {
		return nil, err
	}

	if len(input) != int(size) {
		return nil, io.ErrUnexpectedEOF
	}

	return input, nil
}

func dsmChunk(input []byte) (string, []byte, []byte, error) {
	if len(input) < 8 {
		return "", nil, nil, io.ErrUnexpectedEOF
	}

	size := binary.LittleEndian.Uint32(input[4:])
	if uint64(size) > uint64(len(input)-8) {
		return "", nil, nil, io.ErrUnexpectedEOF
	}

	end := 8 + int(size)
	return string(input[:4]), input[8:end:end], input[end:], nil
}

func DSIK(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var head [12]byte
	if _, err := io.ReadFull(reader, head[:]); err != nil {
		return nil, err
	}

	var input []byte
	var err error
	switch string(head[:4]) {
	case "RIFF":
		size := binary.LittleEndian.Uint32(head[4:])
		if string(head[8:]) != "DSMF" || size < 4 {
			return nil, errInvalidModule
		}

		input, err = dsmReadSized(reader, size-4)
	case "DSMF":
		if _, err := io.ReadFull(reader, head[8:]); err != nil {
			return nil, err
		}

		input, err = dsmRead(reader)
	default:
		return nil, errInvalidModule
	}

	if err != nil {
		return nil, err
	}

	tag, header, input, err := dsmChunk(input)
	if err != nil || tag != "SONG" || len(header) < 64 {
		return nil, errInvalidModule
	}

	word := binary.LittleEndian.Uint16
	restart := int(word(header[34:]))
	count, instruments := int(word(header[36:])), int(word(header[38:]))
	patternCount, channels := int(word(header[40:])), int(word(header[42:]))
	if count < 1 || count > 128 || len(header) < 64+count || restart > 128 || instruments > 255 || patternCount < 1 || patternCount > 256 || channels < 1 || channels > 16 {
		return nil, errInvalidModule
	}

	orders := header[64 : 64+count]
	for _, order := range orders {
		if order < byte(index.NextPattern) && int(order) >= patternCount {
			return nil, errInvalidModule
		}
	}

	patterns := make([]song.Pattern, 0, patternCount)
	samples := make([]s3mfile.SCRSFull, 0, instruments)
	previous := header
	for len(input) != 0 {
		if len(previous)%2 != 0 && input[0] == 0 {
			input = input[1:]
			if len(input) == 0 {
				break
			}
		}

		tag, chunk, rest, err := dsmChunk(input)
		if err != nil {
			return nil, err
		}

		previous, input = chunk, rest
		switch tag {
		case "PATT":
			if len(patterns) == patternCount || len(chunk) < 2 {
				return nil, errInvalidModule
			}

			pattern, err := dsikPattern(chunk[2:], channels)
			if err != nil {
				return nil, err
			}

			patterns = append(patterns, pattern)
		case "INST":
			if len(samples) == instruments || len(chunk) < 64 {
				return nil, errInvalidModule
			}

			long := binary.LittleEndian.Uint32
			sample, err := dsmPCM(chunk[64:], chunk[36:64], long(chunk[16:]), long(chunk[20:]), long(chunk[24:]), long(chunk[32:]), chunk[15], word(chunk[13:]))
			if err != nil {
				return nil, err
			}

			copy(sample.Head.Filename[:], chunk[:12])
			samples = append(samples, sample)
		}
	}

	if len(samples) != instruments || len(patterns) != patternCount {
		return nil, errInvalidModule
	}

	data, err := importedSong(orders, int(header[46]), int(header[47]), channels, 0, samples, true, features)
	if err != nil {
		return nil, err
	}

	data.Name, data.Patterns = dsmText(header[:28]), patterns
	if restart < count {
		data.RestartOrder = index.Order(restart)
	}

	if header[44] != 0 {
		data.GlobalVolume = volume.Volume(min(header[44], 64))
	}

	if master := header[45]; master != 0 {
		gain := int(master & 127)
		if master == 128 {
			gain = min(128, 256/channels)
		}

		data.MixingVolume = volume.FineVolume(min(gain, 127))
		data.SampleMix.PreAmp = mixVolume.Volume(gain) / 128
	}

	for number := range channels {
		if pan := int(header[48+number]); pan <= 128 {
			data.ChannelSettings[number].InitialPanning = panning.FromMOD(byte(min(255, pan*2)))
		}
	}

	return data, nil
}

func dsmPitch(semitone byte) s3mfile.Note {
	return s3mfile.Note(semitone/12<<4 | semitone%12)
}

func dsikPattern(input []byte, channels int) (song.Pattern, error) {
	pattern := importedPattern(dsmRows, channels)
	for row := 0; row < dsmRows && len(input) != 0; {
		flags := input[0]
		input = input[1:]
		if flags == 0 {
			row++
			continue
		}

		size := bits.OnesCount8(flags >> 5)
		if flags&0x10 != 0 {
			size += 2
		}

		if len(input) < size {
			return nil, io.ErrUnexpectedEOF
		}

		event := input[:size]
		input = input[size:]
		number := int(flags & 15)
		if number >= channels {
			continue
		}

		cells := pattern[row].(layout.Row)
		if flags&0xc0 != 0 {
			pitch := s3mfile.Note(s3mfile.EmptyNote)
			if cells[number].HasNote() {
				pitch = cells[number].Note
			}

			if flags&0x80 != 0 {
				if note := event[0]; note > 0 && note <= 108 {
					pitch = dsmPitch(note - 1)
				} else if note == 0xfe {
					pitch = 0xfe
				}

				event = event[1:]
			}

			instrument := cells[number].Instrument
			if flags&0x40 != 0 {
				instrument, event = event[0], event[1:]
			}

			setNote(cells, number, pitch, instrument)
		}

		if flags&0x20 != 0 {
			setVolume(cells, number, min(event[0], 64))
			event = event[1:]
		}

		if flags&0x10 != 0 {
			dsmEffect(cells, number, event[0], event[1])
		}
	}

	return pattern, nil
}

func dsmEffect(row layout.Row, number int, effect, param byte) {
	const commands = "JFEGHLKRXODB"
	switch {
	case effect == 0 && param == 0:
		return
	case effect < byte(len(commands)):
		setCommand(row, number, commands[effect], param)
	case effect == 12:
		setVolume(row, number, min(param, 64))
	case effect == 13:
		setCommand(row, number, 'C', param)
	case effect == 14:
		value := param & 15
		switch param >> 4 {
		case 1, 2:
			setCommand(row, number, 'G'-(param>>4), 0xf0|value)
		case 9:
			setCommand(row, number, 'Q', value)
		case 10:
			setCommand(row, number, 'D', value<<4|15)
		case 11:
			setCommand(row, number, 'D', 0xf0|value)
		case 15:
			return
		default:
			prefix := [...]byte{0, 0, 0, 1, 3, 2, 11, 4, 8, 0, 0, 0, 12, 13, 14}
			if param>>4 == 5 {
				value ^= 8
			}

			setCommand(row, number, 'S', prefix[param>>4]<<4|value)
		}
	case effect == 15 && param >= 32:
		setCommand(row, number, 'T', param)
	case effect == 15:
		setCommand(row, number, 'A', param)
	}
}
