package modconv

import (
	"encoding/binary"
	"errors"
	"io"
	"math"

	modfile "github.com/gotracker/goaudiofile/music/tracked/mod"
)

func ReadSoundtracker(reader io.Reader) (*modfile.File, int, error) {
	const (
		channels     = 4
		patternLimit = 64
		defaultTempo = 120
		defaultBPM   = 125
		palClock     = 709379
		clockDivider = 122
	)

	var file modfile.File
	var header struct {
		Name        [20]byte
		Instruments [15]modfile.InstrumentHeader
		Length      byte
		Tempo       byte
		Orders      [128]byte
	}

	if err := binary.Read(reader, binary.LittleEndian, &header); err != nil {
		return nil, 0, err
	}

	invalid := errors.New("invalid 15-sample Soundtracker module")
	validName := func(name []byte) bool {
		for _, value := range name {
			if value != 0 && value < ' ' {
				return false
			}
		}

		return true
	}

	if !validName(header.Name[:]) || header.Length == 0 || int(header.Length) > len(header.Orders) || header.Tempo > 220 {
		return nil, 0, invalid
	}

	var active [patternLimit]bool
	for idx, order := range header.Orders {
		if order >= patternLimit {
			return nil, 0, invalid
		}

		if idx < int(header.Length) {
			active[order] = true
		}
	}

	var audible bool
	for _, sample := range header.Instruments {
		length, start, loop := sample.Len.Value(), sample.LoopStart.Value()/2, sample.LoopEnd.Value()
		if !validName(sample.Name[:]) || sample.Volume > 64 || sample.FineTune != 0 || start > length || loop > 2 && start+loop > length {
			return nil, 0, invalid
		}

		audible = audible || length > 2 && sample.Volume != 0
	}

	if !audible {
		return nil, 0, invalid
	}

	file.Head.Name, file.Head.SongLen, file.Head.Order = header.Name, header.Length, header.Orders
	copy(file.Head.Instrument[:], header.Instruments[:])
	if _, err := readPayload(reader, &file, channels, channels, patternLimit); err != nil {
		return nil, 0, err
	}

	var hasNote, hasSample, later bool
	for idx, pattern := range file.Patterns {
		for _, row := range pattern {
			for _, cell := range row {
				period := cell.Period()
				if cell[0]&0xf0 != 0 || period != 0 && (period < 113 || period > 856) {
					return nil, 0, invalid
				}

				if !active[idx] {
					continue
				}

				hasNote = hasNote || period != 0
				if number := cell.Instrument(); number != 0 && file.Head.Instrument[number-1].Len.Value() > 2 {
					hasSample = true
				}

				later = later || cell.Effect() >= 0x0b || cell.Effect() == 0 && cell[3] != 0
			}
		}
	}

	if !hasNote || !hasSample {
		return nil, 0, invalid
	}

	for _, pattern := range file.Patterns {
		for _, row := range pattern {
			for idx := range row {
				cell := &row[idx]
				command, param := cell[2]&0x0f, cell[3]
				if later {
					switch command {
					case 0x0c:
						param = min(param&0x7f, 64)
					case 0x0d:
						param = 0
					case 0x0e:
						param &= 1
					case 0x0f:
						param &= 0x0f
					}
				} else {
					switch {
					case command == 1:
						command = 0
					case command == 2 && param&0x0f != 0:
						command, param = 1, param&0x0f
					case command == 2 && param != 0:
						param >>= 4
					default:
						command, param = 0, 0
					}
				}

				cell[2], cell[3] = cell[2]&0xf0|command, param
			}
		}
	}

	for idx, sample := range header.Instruments {
		if loop := sample.LoopEnd.Value(); loop > 2 {
			start := sample.LoopStart.Value() / 2
			file.Samples[idx] = file.Samples[idx][start : start+loop]
			file.Head.Instrument[idx].LoopStart = 0
			file.Head.Instrument[idx].Len = sample.LoopEnd
		}
	}

	bpm := defaultBPM
	if header.Tempo != 0 && header.Tempo != defaultTempo {
		bpm = int(math.Round(2.5 * palClock / (float64(240-header.Tempo) * clockDivider)))
	}

	return &file, bpm, nil
}
