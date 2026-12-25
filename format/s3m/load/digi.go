package load

import (
	"encoding/binary"
	"io"

	modfile "github.com/gotracker/goaudiofile/music/tracked/mod"
	"github.com/gotracker/playback/format/s3m/layout"
	"github.com/gotracker/playback/format/s3m/panning"
	"github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/instrument"
	mixVolume "github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
	"github.com/gotracker/playback/voice/loop"
)

type digiHeader struct {
	Signature  [20]byte
	Version    [5]byte
	Channels   byte
	Packed     byte
	Reserved   [19]byte
	LastPat    byte
	LastOrder  byte
	Orders     [128]byte
	Length     [31]uint32
	LoopStart  [31]uint32
	LoopLength [31]uint32
	Volume     [31]byte
	FineTune   [31]byte
	Name       [32]byte
	Samples    [31][30]byte
}

func DigiBooster(reader io.Reader, features []feature.Feature) (song.Data, error) {
	var header digiHeader
	if err := binary.Read(reader, binary.BigEndian, &header); err != nil {
		return nil, err
	}

	if string(header.Signature[:]) != "DIGI Booster module\x00" || header.Channels == 0 || header.Channels > 8 || int(header.LastOrder) >= len(header.Orders) {
		return nil, errInvalidModule
	}

	var file modfile.File
	file.Head.SongLen, file.Head.Order = header.LastOrder+1, header.Orders
	file.Head.Sig = [4]byte{'0' + header.Channels, 'C', 'H', 'N'}
	for _, order := range header.Orders[:file.Head.SongLen] {
		if order > header.LastPat {
			return nil, errInvalidModule
		}
	}

	file.Patterns = make([]modfile.Pattern, int(header.LastPat)+1)
	for number := range file.Patterns {
		pattern, err := header.pattern(reader)
		if err != nil {
			return nil, err
		}

		for _, row := range pattern {
			for lane, cell := range row {
				if cell.Instrument() > 31 {
					return nil, errInvalidModule
				}

				if cell.Effect() == 8 {
					row[lane][2], row[lane][3] = cell[2]&0xf0, 0
				}
			}
		}

		file.Patterns[number] = pattern
	}

	file.Samples = make([]modfile.SampleData, len(header.Length))
	budget := uint32(amfMaxBytes)
	for slot, length := range header.Length {
		info := &file.Head.Instrument[slot]
		copy(info.Name[:], header.Samples[slot][:])
		info.FineTune, info.Volume = header.FineTune[slot]&15, min(header.Volume[slot], 64)
		if length == 0 {
			continue
		}

		if length > budget {
			return nil, errInvalidModule
		}

		budget -= length
		raw, err := dsmReadSized(reader, length)
		if err != nil {
			return nil, err
		}

		file.Samples[slot] = raw
	}

	data, err := convertMOD(&file, features)
	if err != nil {
		return nil, err
	}

	data.Name = dsmText(header.Name[:])
	data.SampleMix.PreAmp = mixVolume.Volume(256/data.NumChannels) / 128
	for slot, length := range header.Length {
		data.Instruments[slot].Static.Name = dsmText(header.Samples[slot][:])
		begin := header.LoopStart[slot]
		if begin >= length || header.LoopLength[slot] == 0 {
			continue
		}

		end := begin + min(length-begin, header.LoopLength[slot])
		pcm := data.Instruments[slot].Inst.(*instrument.PCM[volume.FineVolume, volume.Volume, panning.Panning])
		pcm.SustainLoop = loop.NewLoop(loop.ModeNormal, loop.Settings{Begin: int(begin), End: int(end)})
	}

	for _, pattern := range data.Patterns {
		for number, source := range pattern {
			row := source.(layout.Row)
			for lane, cell := range row {
				switch {
				case cell.MODEffect == 0xe40:
					row[lane].What &^= 0x80
					row[lane].Command, row[lane].Info, row[lane].MODPeriod = 0, 0, 0
					setNote(row, lane, 0xfe, 0)
					pattern[number] = digiRow{Row: row}
				case cell.MODEffect&0xff0 == 0xe30:
					row[lane].What &^= 0x80
					pattern[number] = digiRow{Row: row}
				case cell.MODEffect&0xff0 == 0xe80:
					setCommand(row, lane, 'S', 0xa0|byte(cell.MODEffect&15))
					pattern[number] = digiRow{Row: row}
				case cell.Command == 'O'-'@':
					pattern[number] = digiRow{Row: row}
				}
			}
		}
	}

	return data, nil
}

func (header *digiHeader) pattern(reader io.Reader) (modfile.Pattern, error) {
	pattern := modfile.NewPattern(int(header.Channels))
	if header.Packed == 0 {
		for number := range header.Channels {
			for _, row := range pattern {
				if _, err := io.ReadFull(reader, row[number][:]); err != nil {
					return modfile.Pattern{}, err
				}
			}
		}

		return pattern, nil
	}

	var size uint16
	if err := binary.Read(reader, binary.BigEndian, &size); err != nil {
		return modfile.Pattern{}, err
	}

	chunk := &io.LimitedReader{R: reader, N: int64(size)}
	var masks [64]byte
	if _, err := io.ReadFull(chunk, masks[:]); err != nil {
		return modfile.Pattern{}, err
	}

	for rowNum, row := range pattern {
		for number := range row {
			if masks[rowNum]&(0x80>>number) == 0 {
				continue
			}

			if _, err := io.ReadFull(chunk, row[number][:]); err != nil {
				return modfile.Pattern{}, err
			}
		}
	}

	if _, err := io.CopyN(io.Discard, chunk, chunk.N); err != nil {
		return modfile.Pattern{}, err
	}

	return pattern, nil
}
