package load

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
)

const (
	galaxyAMFFInstrumentSize = 225
	galaxyAMInstrumentSize   = 326
	galaxyAMFFSampleSize     = 56
	galaxyAMSampleSize       = 60
	galaxySample16Bit        = 0x04
	galaxySampleLoop         = 0x08
	galaxySamplePingPong     = 0x10
	galaxySamplePan          = 0x20
	galaxyMaxSamples         = 255
)

func galaxyInstrument(file *itfile.File, data []byte, isAM bool) error {
	inst := &itfile.IMPIInstrument{GlobalVolume: 128, DefaultPan: 0x80}
	var number, count int
	var keyboard, vibrato, samples []byte
	if isAM {
		kind, header, rest, err := galaxyChunk(data, true)
		if err != nil || kind != "INST" || len(header) < galaxyAMInstrumentSize {
			return errors.New("invalid AM instrument header")
		}

		size := binary.LittleEndian.Uint32(header)
		if size < galaxyAMInstrumentSize-4 || size > uint32(len(header)-4) {
			return errors.New("invalid AM instrument size")
		}

		number = int(header[5])
		copy(inst.Name[:], header[6:38])
		keyboard, vibrato = header[38:166], header[166:173]
		inst.VolumeEnvelope = galaxyAMEnvelope(header[180:228], 32767/64, 0)
		inst.PitchEnvelope = galaxyAMEnvelope(header[228:276], 8192/64, 4096)
		inst.PanningEnvelope = galaxyAMEnvelope(header[276:324], 65536/64, 32768)
		inst.Fadeout = binary.LittleEndian.Uint16(header[226:])
		count = int(binary.LittleEndian.Uint16(header[324:]))
		samples = rest
		if int(size)+4 < len(header) {
			if len(rest) != 0 {
				return errors.New("ambiguous AM sample chunks")
			}

			samples = header[4+size:]
		}
	} else {
		if len(data) < galaxyAMFFInstrumentSize {
			return io.ErrUnexpectedEOF
		}

		number, count = int(data[1]), int(data[30])
		copy(inst.Name[:], data[2:30])
		keyboard, vibrato = data[31:151], data[151:158]
		inst.VolumeEnvelope = galaxyAMFFEnvelope(data[158:223], false)
		inst.PanningEnvelope = galaxyAMFFEnvelope(data[158:223], true)
		inst.Fadeout = binary.LittleEndian.Uint16(data[223:])
		samples = data[galaxyAMFFInstrumentSize:]
	}

	if number >= 255 || len(file.Samples)+count > galaxyMaxSamples {
		return errors.New("instrument or sample exceeds IT slot range")
	}

	for len(file.Instruments) <= number {
		file.Instruments = append(file.Instruments, nil)
	}

	if file.Instruments[number] != nil {
		return errors.New("duplicate instrument")
	}

	inst.SampleCount = byte(count)
	for key := range inst.NoteSampleKeyboard {
		slot := int(keyboard[key])
		if slot < count {
			inst.NoteSampleKeyboard[key] = itfile.NoteSample{Note: itfile.Note(key), Sample: byte(len(file.Samples) + slot + 1)}
		}
	}

	file.Instruments[number] = inst
	for slot := range count {
		sample, rest, err := galaxySample(samples, vibrato, isAM)
		if err != nil {
			return fmt.Errorf("sample %d: %w",
				slot,
				err)
		}

		file.Samples = append(file.Samples, sample)
		samples = rest
	}

	if len(samples) != 0 {
		return errors.New("excess sample data")
	}

	return nil
}

func galaxySample(input, vibrato []byte, isAM bool) (itfile.FullSample, []byte, error) {
	const chunkPrefix = 8
	var sample itfile.FullSample
	header := &sample.Header
	var flags uint16
	var pan byte
	var fields, pcm, rest []byte
	if isAM {
		kind, form, tail, err := galaxyChunk(input, true)
		if err != nil || kind != "RIFF" || len(form) < 4 || string(form[:4]) != "AS  " {
			return sample, nil, errors.New("invalid AM sample form")
		}

		kind, data, extra, err := galaxyChunk(form[4:], true)
		if err != nil || kind != "SAMP" || len(extra) != 0 || len(data) < galaxyAMSampleSize {
			return sample, nil, errors.New("invalid AM sample chunk")
		}

		rest = tail
		size := binary.LittleEndian.Uint32(data)
		if size < galaxyAMSampleSize-4 || size > uint32(len(data)-4) {
			return sample, nil, errors.New("invalid AM sample size")
		}

		scale := func(field []byte) byte {
			return byte(min(int(binary.LittleEndian.Uint16(field)), 32767) * 64 / 32767)
		}
		copy(header.Name[:], data[4:36])
		pan, header.Volume = scale(data[36:]), itfile.Volume(scale(data[38:]))
		flags = binary.LittleEndian.Uint16(data[40:])
		fields, pcm = data[44:60], data[4+size:]
	} else {
		if len(input) < chunkPrefix+galaxyAMFFSampleSize || string(input[:4]) != "SAMP" {
			return sample, nil, errors.New("invalid AMFF sample chunk")
		}

		data := input[chunkPrefix:]
		copy(header.Name[:], data[:28])
		pan, header.Volume = min(data[28], 64), itfile.Volume(min(data[29], 64))
		flags = binary.LittleEndian.Uint16(data[30:])
		fields, pcm = data[32:48], data[galaxyAMFFSampleSize:]
	}

	header.Length = binary.LittleEndian.Uint32(fields)
	header.LoopBegin = binary.LittleEndian.Uint32(fields[4:])
	header.LoopEnd = binary.LittleEndian.Uint32(fields[8:])
	header.C5Speed = binary.LittleEndian.Uint32(fields[12:])
	header.Flags = itfile.SampleFlagSampleExists
	header.ConvertFlags = itfile.ConvertFlagSignedSamples
	header.GlobalVolume = 64
	width := uint64(1)
	if flags&galaxySample16Bit != 0 {
		header.Flags |= itfile.SampleFlag16Bit
		width = 2
	}

	pcmSize := uint64(header.Length) * width
	if pcmSize > uint64(len(pcm)) || isAM && pcmSize != uint64(len(pcm)) {
		return sample, nil, errors.New("PCM length mismatch")
	}

	if !isAM {
		declared := uint64(binary.LittleEndian.Uint32(input[4:]))
		bodySize := galaxyAMFFSampleSize + pcmSize
		if declared != bodySize && declared != chunkPrefix+bodySize {
			return sample, nil, errors.New("AMFF sample size mismatch")
		}

		rest, pcm = pcm[pcmSize:], pcm[:pcmSize:pcmSize]
	}

	if flags&galaxySampleLoop != 0 {
		header.Flags |= itfile.SampleFlagUseLoop
		if flags&galaxySamplePingPong != 0 {
			header.Flags |= itfile.SampleFlagPingPongLoop
		}
	}

	if flags&galaxySamplePan != 0 {
		header.DefaultPan = itfile.SamplePanValue(pan | 0x80)
	}

	waveforms := [...]byte{0, 2, 4, 1, 3}
	if int(vibrato[0]) < len(waveforms) {
		header.VibratoType = waveforms[vibrato[0]]
	}

	header.VibratoSweep = vibrato[1]
	header.VibratoDepth = byte(binary.LittleEndian.Uint16(vibrato[3:]) / 4)
	header.VibratoSpeed = byte(binary.LittleEndian.Uint16(vibrato[5:]) / 16)
	if header.VibratoDepth != 0 || header.VibratoSpeed != 0 {
		header.VibratoSweep = 255 - header.VibratoSweep
	}

	sample.Data = pcm
	return sample, rest, nil
}
