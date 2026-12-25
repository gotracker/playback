package load

import (
	"encoding/binary"
	"io"
	"math/bits"
	"strings"

	modfile "github.com/gotracker/goaudiofile/music/tracked/mod"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

type iceHeader struct {
	Name        [20]byte
	Instruments [31]modfile.InstrumentHeader
	Orders      byte
	Tracks      byte
	Sequence    [128][4]byte
	Magic       [4]byte
}

func (header *iceHeader) read(reader io.Reader) error {
	if err := binary.Read(reader, binary.LittleEndian, header); err != nil {
		return err
	}

	if string(header.Magic[:]) != "MTN\x00" && string(header.Magic[:]) != "IT10" {
		return errInvalidModule
	}

	if header.Orders == 0 || int(header.Orders) > len(header.Sequence) {
		return errInvalidModule
	}

	const invalidLimit = 40
	var invalid int
	for idx := range header.Instruments {
		sample := &header.Instruments[idx]
		if sample.Volume > 64 {
			invalid++
			sample.Volume = 64
		}

		if sample.FineTune > 15 {
			invalid++
		}

		if sample.LoopStart.Value()/2 > sample.Len.Value() {
			invalid++
		}

		for pos, value := range sample.Name {
			if value != 0 && value < ' ' {
				sample.Name[pos] = ' '
			}
		}
	}

	if invalid > invalidLimit {
		return errInvalidModule
	}

	for order, tracks := range header.Sequence {
		for _, track := range tracks {
			if track > header.Tracks || order < int(header.Orders) && track == header.Tracks {
				return errInvalidModule
			}
		}
	}

	return nil
}

func Ice(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header iceHeader
	if err := header.read(reader); err != nil {
		return nil, err
	}

	tracks := make([][64]modfile.Channel, header.Tracks)
	if err := binary.Read(reader, binary.BigEndian, tracks); err != nil {
		return nil, err
	}

	var file modfile.File
	file.Head.Name, file.Head.Instrument = header.Name, header.Instruments
	file.Head.SongLen, file.Head.Sig = header.Orders, header.Magic
	file.Patterns = make([]modfile.Pattern, header.Orders)
	var swing byte
	for order := range file.Patterns {
		file.Head.Order[order] = byte(order)
		sequence := header.Sequence[order]
		pattern := modfile.NewPattern(len(sequence))
		for rowNum, row := range pattern {
			for number, track := range sequence {
				cell := tracks[track][rowNum]
				if int(cell.Instrument()) > len(header.Instruments) {
					return nil, errInvalidModule
				}

				row[number] = cell
			}

			swing = iceEffects(row, swing)
		}

		file.Patterns[order] = pattern
	}

	file.Samples = make([]modfile.SampleData, len(header.Instruments))
	for idx, sample := range header.Instruments {
		length := sample.Len.Value()
		if length <= 2 {
			continue
		}

		file.Samples[idx] = make(modfile.SampleData, length)
		if _, err := io.ReadFull(reader, file.Samples[idx]); err != nil {
			return nil, err
		}
	}

	data, err := convertMOD(&file, features)
	if err != nil {
		return nil, err
	}

	data.Name = strings.TrimRight(data.Name, " \x00")
	data.Amiga = true
	for idx := range data.ChannelSettings {
		data.ChannelSettings[idx].Memory.Shared.ProTracker = true
	}

	return data, nil
}

func iceEffects(row modfile.Row, swing byte) byte {
	var free *modfile.Channel
	var explicit bool
	for idx := range row {
		cell := &row[idx]
		switch cell.Effect() {
		case 5, 6, 7, 8, 9:
			cell[2], cell[3] = cell[2]&0xf0, 0
		case 0x0c:
			cell[3] = min(cell[3], 64)
		case 0x0e:
			if cell[3] >= 0x10 {
				cell[2], cell[3] = cell[2]&0xf0, 0
			}
		case 0x0f:
			explicit = true
			high, low := cell[3]>>4, cell[3]&15
			if high != 0 {
				if low != 0 && high != low {
					swing = cell[3]
				}

				cell[3] = high
			}
		}

		if free == nil && cell.Effect() == 0 && cell[3] == 0 {
			free = cell
		}
	}

	if swing != 0 && !explicit && free != nil {
		free[2] |= 0x0f
		free[3] = swing >> 4
	}

	return bits.RotateLeft8(swing, 4)
}
