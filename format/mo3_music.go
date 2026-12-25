package format

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"

	"github.com/gotracker/playback/index"
)

const (
	mo3HeaderSize     = 422
	mo3InstrumentSize = 826
	mo3SampleSize     = 41
	mo3PackedLimit    = 48 << 20
	mo3CellLimit      = 2 << 20
	mo3Linear         = 0x01
	mo3S3M            = 0x02
	mo3MTM            = 0x08
	mo3MOD            = 0x80
	mo3IT             = 0x100
	mo3XM             = 0
	mo3Instruments    = 0x200
	mo3Plugins        = 0x100000
)

var mo3LE = binary.LittleEndian

type mo3Music struct {
	version                        byte
	name, message, header, tracker []byte
	flags                          uint32
	dialect, channels, restart     int
	speed, tempo                   byte
	orders                         []byte
	tracks                         [][]byte
	assignments, lengths           []byte
	instruments                    []mo3Record
	samples                        []mo3Sample
}

func mo3ReadMusic(reader *bufio.Reader) (*mo3Music, error) {
	var header [8]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}

	size := mo3LE.Uint32(header[4:])
	if string(header[:3]) != "MO3" || header[3] > 5 || size < mo3HeaderSize+2 || size > mo3MusicLimit {
		return nil, errMO3
	}

	music := &mo3Music{version: header[3]}
	var source io.ByteReader = reader
	if music.version == 5 {
		var packed uint32
		if err := binary.Read(reader, mo3LE, &packed); err != nil {
			return nil, err
		}

		if packed == 0 || packed > mo3PackedLimit {
			return nil, errMO3
		}

		chunk, err := io.ReadAll(io.LimitReader(reader, int64(packed)))
		if err != nil || len(chunk) != int(packed) {
			return nil, io.ErrUnexpectedEOF
		}

		source = bytes.NewReader(chunk)
	}

	data, err := mo3Unpack(source, int(size))
	if err != nil {
		return nil, err
	}

	input := mo3Cursor{data: data}
	music.name, music.message = input.text(), input.text()
	music.header = input.take(mo3HeaderSize)
	if input.err != nil {
		return nil, input.err
	}

	head := music.header
	music.channels = int(head[0])
	orders := int(mo3LE.Uint16(head[1:]))
	music.restart = int(mo3LE.Uint16(head[3:]))
	patterns := int(mo3LE.Uint16(head[5:]))
	tracks := int(mo3LE.Uint16(head[7:]))
	instruments := int(mo3LE.Uint16(head[9:]))
	samples := int(mo3LE.Uint16(head[11:]))
	if music.channels < 1 || music.channels > 64 || orders < 1 || orders > 256 || music.restart > orders || patterns < 1 || patterns > 256 || instruments > 255 || samples > 4096 {
		return nil, errMO3
	}

	music.speed, music.tempo = head[13], head[14]
	if music.speed == 0 {
		music.speed = 6
	}

	if music.tempo == 0 {
		music.tempo = 125
	}

	music.flags = mo3LE.Uint32(head[15:])
	for _, dialect := range []int{mo3IT, mo3S3M, mo3MOD, mo3MTM} {
		if music.flags&uint32(dialect) != 0 {
			music.dialect = dialect
			break
		}
	}

	music.orders = input.take(orders)
	separators := music.dialect != mo3XM && music.dialect != mo3MOD
	var playable, stopped bool
	for _, order := range music.orders {
		switch index.Pattern(order) {
		case index.InvalidPattern, index.NextPattern:
			if !separators {
				return nil, errMO3
			}

			stopped = stopped || index.Pattern(order) == index.InvalidPattern
		default:
			if int(order) >= patterns {
				return nil, errMO3
			}

			playable = playable || !stopped
		}
	}

	if !playable {
		return nil, errMO3
	}

	music.assignments = input.take(patterns * music.channels * 2)
	music.lengths = input.take(patterns * 2)
	if input.err != nil {
		return nil, input.err
	}

	maxRows := 1024
	if music.dialect == mo3S3M {
		maxRows = int(^index.Row(0)) + 1
	}

	budget := mo3CellLimit
	for pattern := range patterns {
		rows := music.rows(pattern)
		width := music.channels
		if music.dialect == mo3IT {
			width = 64
		}

		budget -= rows * width
		if rows < 1 || rows > maxRows || budget < 0 {
			return nil, errMO3
		}
	}

	music.tracks = make([][]byte, tracks)
	for number := range music.tracks {
		music.tracks[number] = input.chunk(2<<20 - 1)
		if input.err != nil {
			return nil, input.err
		}
	}

	music.instruments = make([]mo3Record, instruments)
	for number := range music.instruments {
		music.instruments[number] = input.record(music.version, mo3InstrumentSize)
	}

	music.samples = make([]mo3Sample, samples)
	for number := range music.samples {
		sample := &music.samples[number]
		sample.mo3Record = input.record(music.version, mo3SampleSize)
		if input.err != nil {
			return nil, input.err
		}

		sample.flags = mo3LE.Uint16(sample.header[20:])
		sample.frames = mo3LE.Uint32(sample.header[8:])
		sample.packed = int32(mo3LE.Uint32(sample.header[35:]))
		if music.version == 5 && sample.flags&mo3Codec == mo3SharedVorbis {
			if offset := input.take(2); offset != nil {
				sample.shared = int(int16(mo3LE.Uint16(offset)))
			}
		}
	}

	if music.flags&mo3Plugins != 0 && len(input.data) != 0 {
		if input.take(1)[0]&1 != 0 {
			input.take(music.channels * 4)
		}

		for len(input.data) != 0 && input.take(1)[0] != 0 {
			input.chunk(mo3MusicLimit)
		}
	}

	for len(input.data) >= 8 {
		kind := string(input.take(4))
		chunk := input.chunk(mo3MusicLimit)
		if kind == "VERS" {
			music.tracker = chunk
		}
	}

	return music, input.err
}

func (music *mo3Music) rows(pattern int) int {
	return int(mo3LE.Uint16(music.lengths[pattern*2:]))
}
