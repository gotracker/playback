package load

import (
	"errors"
	"math"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
)

const (
	amsPackedMask = 0x03
	amsWide       = 0x04
	amsWideV1     = 0x80
	amsLoop       = 0x08
	amsPingPong   = 0x10
	amsReverse    = 0x40
	amsBaseRate   = 8363
)

type amsSample struct {
	itfile.FullSample
	name    string
	packed  bool
	reverse bool
}

func readAMSSample(src *amsReader, velvet bool) amsSample {
	var sample amsSample
	header := &sample.Header
	if velvet {
		sample.name = src.name()
	}

	header.Length, header.LoopBegin, header.LoopEnd = src.u32(), src.u32(), src.u32()
	if velvet {
		src.u16()
	}

	panTune, rate := src.u8(), src.u16()
	var transpose int8
	if velvet {
		transpose = int8(src.u8())
	}

	if rate == 0 {
		rate = amsBaseRate
	}

	fine := int8(panTune<<4) >> 4
	semitones := float64(transpose) + float64(fine)/8
	header.C5Speed = uint32(math.Round(2 * float64(rate) * math.Exp2(semitones/12)))
	if pan := panTune & 0xf0; pan != 0 {
		header.DefaultPan = itfile.SamplePanValue(0x80 | pan>>2)
	}

	header.Volume = itfile.Volume((int(min(src.u8(), 127))*64 + 63) / 127)
	header.GlobalVolume = itfile.DefaultVolume
	header.ConvertFlags = itfile.ConvertFlagSignedSamples
	header.Flags = itfile.SampleFlagSampleExists
	flags := src.u8()
	sample.packed = flags&amsPackedMask != 0
	if flags&amsWide != 0 || !velvet && flags&amsWideV1 != 0 {
		header.Flags |= itfile.SampleFlag16Bit
	}

	if !velvet || flags&amsLoop != 0 {
		header.Flags |= itfile.SampleFlagUseLoop
		if velvet && flags&amsPingPong != 0 {
			header.Flags |= itfile.SampleFlagPingPongLoop
		}

		sample.reverse = velvet && flags&amsReverse != 0
	}

	return sample
}

func (sample *amsSample) readPCM(src *amsReader, remaining *uint64) error {
	size := uint64(sample.Header.Length)
	if size == 0 {
		return nil
	}

	if sample.Header.Flags.Is16Bit() {
		size *= 2
	}

	if size > *remaining {
		return errors.New("AMS: sample size limit exceeded")
	}

	*remaining -= size
	if !sample.packed {
		sample.Data = src.take(int(size))
		return src.err
	}

	decoded, encoded, escape := src.u32(), src.u32(), src.u8()
	block := src.take(int(encoded))
	if src.err != nil {
		return src.err
	}

	if uint64(decoded) != size && decoded != sample.Header.Length || size > 85*uint64(encoded) || uint64(encoded) > size*2 {
		return errors.New("AMS: invalid packed sample sizes")
	}

	sample.Data = make([]byte, int(size))
	return unpackAMS(block, escape, sample.Data)
}
