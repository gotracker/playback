package load

import (
	"encoding/binary"
	"errors"
	"math"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
	"github.com/gotracker/playback/format/it/panning"
)

const (
	mt2External = 0x05
	mt2Sync     = 0x02
	mt2Nearest  = 0x08
)

type mt2Sample struct {
	itfile.FullSample
	name   string
	size   uint32
	flags  byte
	pan    int8
	center int8
}

func readMT2Samples(src *amsReader, count int) ([]mt2Sample, error) {
	samples := make([]mt2Sample, count)
	for slot := range 256 {
		name := src.take(32)
		fields := src.take(int(src.u32()))
		if src.err != nil {
			return nil, src.err
		}

		if slot >= count || len(fields) == 0 {
			continue
		}

		if len(fields) < 26 {
			return nil, errors.New("MT2: short sample header")
		}

		sample := &samples[slot]
		sample.name, sample.size = mt2Name(name), binary.LittleEndian.Uint32(fields)
		sample.flags, sample.pan, sample.center = fields[10], int8(fields[22]), int8(fields[23])
		header := &sample.Header
		header.C5Speed = binary.LittleEndian.Uint32(fields[4:])
		header.Flags = itfile.SampleFlagSampleExists
		header.ConvertFlags = itfile.ConvertFlagSignedSamples | itfile.ConvertFlagSampleDelta
		stride := uint32(1)
		if fields[8] > 1 {
			header.Flags |= itfile.SampleFlag16Bit
			stride *= 2
		}

		if fields[9] > 1 {
			header.Flags |= itfile.SampleFlagStereo
			stride *= 2
		}

		if sample.size%stride != 0 || header.C5Speed > math.MaxInt32 {
			return nil, errors.New("MT2: invalid PCM dimensions")
		}

		header.Length = sample.size / stride
		header.GlobalVolume = 64
		header.Volume = itfile.Volume(min(binary.LittleEndian.Uint16(fields[20:])>>9, 64))
		header.LoopBegin = binary.LittleEndian.Uint32(fields[12:])
		header.LoopEnd = binary.LittleEndian.Uint32(fields[16:])
		if fields[11] == 1 || fields[11] == 2 {
			header.Flags |= itfile.SampleFlagUseLoop
			if fields[11] == 2 {
				header.Flags |= itfile.SampleFlagPingPongLoop
			}
		}
	}

	return samples, nil
}

func (sample *mt2Sample) readPCM(src *amsReader) error {
	if sample.flags&mt2External != 0 {
		length := src.u32()
		src.take(12)
		src.take(int(length))
		sample.Header.Length = 0
		return src.err
	}

	sample.Data = src.take(int(sample.size))
	if src.err != nil || !sample.Header.Flags.IsStereo() {
		return src.err
	}

	half := len(sample.Data) / 2
	left, difference := sample.Data[:half], sample.Data[half:]
	if sample.Header.Flags.Is16Bit() {
		order := binary.LittleEndian
		for offset := 0; offset < half; offset += 2 {
			order.PutUint16(difference[offset:], order.Uint16(difference[offset:])+order.Uint16(left[offset:]))
		}
	} else {
		for offset, delta := range left {
			difference[offset] += delta
		}
	}

	return nil
}

func (sample *mt2Sample) tuned(voice *amsPCM, fine int8) (itfile.FullSample, error) {
	result := sample.FullSample
	semitones := 49 - float64(sample.center) + float64(fine)/128
	rate := math.Round(float64(result.Header.C5Speed) * math.Exp2(semitones/12))
	if rate > math.MaxInt32 {
		return result, errors.New("MT2: sample tuning out of range")
	}

	result.Header.C5Speed = uint32(rate)
	if sample.pan != -128 {
		voice.Panning.Set(panning.Panning(int(sample.pan) + 128))
	}

	return result, nil
}
