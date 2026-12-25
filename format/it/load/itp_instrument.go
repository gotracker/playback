package load

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
)

const itpMaxSamples = 255

func addITPInstrument(file *itfile.File, slot int, raw []byte, remaining *uint64) error {
	if len(raw) < 4 {
		return io.ErrUnexpectedEOF
	}

	var keyboard []itfile.NoteSample
	var headerSize, count int
	switch string(raw[:4]) {
	case "IMPI":
		var inst itfile.IMPIInstrument
		size, err := binary.Decode(raw, binary.LittleEndian, &inst)
		if err != nil {
			return err
		}

		headerSize, count = size, int(inst.SampleCount)
		if inst.TrackerVersion != 0 && inst.TrackerVersion < 0x200 {
			var old itfile.IMPIInstrumentOld
			if _, err := binary.Decode(raw, binary.LittleEndian, &old); err != nil {
				return err
			}

			file.Instruments[slot], keyboard = &old, old.NoteSampleKeyboard[:]
		} else {
			file.Instruments[slot], keyboard = &inst, inst.NoteSampleKeyboard[:]
		}

	case "IMPS", "RIFF":
		inst := &itfile.IMPIInstrument{GlobalVolume: 128, DefaultPan: 0x80, SampleCount: 1}
		file.Instruments[slot], keyboard = inst, inst.NoteSampleKeyboard[:]
		count = 1
		for key := range keyboard {
			keyboard[key] = itfile.NoteSample{Note: itfile.Note(key), Sample: 1}
		}

		if string(raw[:4]) == "RIFF" {
			sample, err := itpWave(raw, remaining)
			if err != nil {
				return err
			}

			index, err := storeITPSample(file, sample)
			if err != nil {
				return err
			}

			for key := range keyboard {
				keyboard[key].Sample = index
			}

			return nil
		}

	default:
		return errors.New("unsupported ITP instrument format")
	}

	stride := binary.Size(itfile.Sample{})
	start := headerSize + count*stride
	if start > len(raw) {
		return io.ErrUnexpectedEOF
	}

	var mapping [itpMaxSamples + 1]byte
	for sample := range count {
		var header itfile.Sample
		if _, err := binary.Decode(raw[headerSize+sample*stride:], binary.LittleEndian, &header); err != nil {
			return err
		}

		offset := header.SamplePointer.Offset()
		if header.Length == 0 {
			offset = start
		}

		if offset < start || offset > len(raw) {
			return fmt.Errorf("invalid sample data offset %d", offset)
		}

		decoded, err := itpSample(header, raw[offset:], remaining)
		if err != nil {
			return fmt.Errorf("sample %d: %w", sample+1, err)
		}

		mapping[sample+1], err = storeITPSample(file, decoded)
		if err != nil {
			return err
		}
	}

	for key := range keyboard {
		local := keyboard[key].Sample
		if int(local) > count {
			return fmt.Errorf("invalid ITI sample reference %d", local)
		}

		keyboard[key].Sample = mapping[local]
	}

	return nil
}

func storeITPSample(file *itfile.File, sample itfile.FullSample) (byte, error) {
	for slot := range file.Samples {
		if file.Samples[slot].Header.IMPS[0] == 0 {
			file.Samples[slot] = sample
			return byte(slot + 1), nil
		}
	}

	if len(file.Samples) >= itpMaxSamples {
		return 0, errors.New("ITP sample index limit exceeded")
	}

	file.Samples = append(file.Samples, sample)
	return byte(len(file.Samples)), nil
}

func itpSample(header itfile.Sample, raw []byte, remaining *uint64) (itfile.FullSample, error) {
	var sample itfile.FullSample
	if string(header.IMPS[:]) != "IMPS" || header.Length != 0 && !header.Flags.DoesSampleExist() {
		return sample, errors.New("invalid IMPS header")
	}

	switch header.ConvertFlags {
	case 0x40, 0x80, 0xff:
		return sample, errors.New("unsupported FM, external or ADPCM sample")
	}

	cost, err := mptSampleBytes(header, raw, *remaining)
	if err != nil {
		return sample, err
	}

	if !header.Flags.IsCompressed() {
		if cost > uint64(len(raw)) {
			return sample, io.ErrUnexpectedEOF
		}

		raw = raw[:cost]
	}

	*remaining -= cost
	header.Volume = min(header.Volume, 64)
	return itfile.FullSample{Header: header, Data: raw}, nil
}
