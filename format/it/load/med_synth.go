package load

import "errors"

const (
	medHybrid    = -2
	medSynthetic = -1
	medSynthSize = 272
	medTableSize = 128
	medMaxWaves  = 64
)

type medSynth struct {
	waves  [][]byte
	tables [2][]byte
	speeds [2]byte
	hold   int
	decay  int
}

func (inst *medInstrument) synth(data []byte, offset, length int) (*medSynth, error) {
	body := offset + medInstrumentSize
	fields := medRange(data, body, length)
	if len(fields) < medSynthSize {
		return nil, errors.New("truncated synth header")
	}

	volumeSize, waveSize := medWord(fields[8:]), medWord(fields[10:])
	count := medWord(fields[14:])
	if count == 0xffff {
		count = 0
	}

	if volumeSize > medTableSize || waveSize > medTableSize || count > medMaxWaves {
		return nil, errors.New("invalid synth dimensions")
	}

	program := &medSynth{
		waves:  make([][]byte, count),
		tables: [2][]byte{fields[16 : 16+volumeSize], fields[144 : 144+waveSize]},
		speeds: [2]byte{fields[12], fields[13]},
	}
	if len(inst.ext) >= 2 {
		program.hold, program.decay = int(inst.ext[0]), int(inst.ext[1])
	}

	table := body + length
	if length >= medSynthSize+4*count {
		table = body + medSynthSize
	}

	pointers := medRange(data, table, 4*count)
	if pointers == nil {
		return nil, errors.New("truncated waveform table")
	}

	for number := range count {
		relative := medOffset(pointers[4*number:])
		if relative < table+4*count-offset || relative > len(data)-offset {
			return nil, errors.New("invalid waveform pointer")
		}

		start := offset + relative
		var wave []byte
		if number == 0 && inst.kind == medHybrid {
			header := medRange(data, start, medInstrumentSize)
			if header == nil || medWord(header[4:]) != 0 {
				return nil, errors.New("invalid hybrid sample header")
			}

			wave = medRange(data, start+medInstrumentSize, medOffset(header))
		} else {
			header := medRange(data, start, 2)
			if header == nil {
				return nil, errors.New("missing waveform length")
			}

			wave = medRange(data, start+2, medWord(header)*2)
		}

		if len(wave) == 0 {
			return nil, errors.New("empty or truncated waveform")
		}

		program.waves[number] = wave
	}

	return program, nil
}
