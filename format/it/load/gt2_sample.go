package load

import (
	"encoding/binary"
	"errors"
	"io"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
)

func gt2Sample(file *itfile.File, data []byte, modern bool) error {
	const (
		legacySize = 56
		modernSize = 78
	)
	if len(data) < legacySize || modern && len(data) < modernSize {
		return io.ErrUnexpectedEOF
	}

	number := graoumfWord(data)
	if number < 1 || number > 255 {
		return errors.New("invalid sample slot")
	}

	for len(file.Samples) < number {
		file.Samples = append(file.Samples, itfile.FullSample{})
	}

	sample := &file.Samples[number-1]
	header := &sample.Header
	if header.Flags.DoesSampleExist() {
		return errors.New("duplicate sample slot")
	}

	copy(header.Name[:], graoumfName(data[2:30]))
	header.Flags, header.ConvertFlags = itfile.SampleFlagSampleExists, itfile.ConvertFlagSignedSamples
	header.Volume = 64
	var bits, pan, volume, fine, loopType, filenameLen int
	var rate uint32
	var fields, pcm []byte
	var stereo, littleEndian, pingPong bool
	if modern {
		if graoumfWord(data[30:]) != 0 || graoumfWord(data[48:]) != 0 {
			return errors.New("external or encoded SAM2 samples are not supported")
		}

		bits, pan, volume, fine = graoumfWord(data[32:]), graoumfWord(data[38:]), graoumfWord(data[40:]), graoumfWord(data[42:])
		endian, channels := graoumfWord(data[34:]), graoumfWord(data[36:])
		loopType, filenameLen = graoumfWord(data[44:]), graoumfWord(data[50:])
		if endian > 1 || channels < 1 || channels > 2 || loopType > 2 {
			return errors.New("invalid SAM2 sample format")
		}

		stereo, littleEndian = channels == 2, endian == 1
		rate, fields = binary.BigEndian.Uint32(data[54:]), data[58:]
		offset := binary.BigEndian.Uint32(data[74:])
		if offset < modernSize+gt2ChunkSize || offset-gt2ChunkSize > uint32(len(data)) {
			return errors.New("invalid SAM2 data offset")
		}

		pcm = data[offset-gt2ChunkSize:]
	} else {
		if graoumfWord(data[54:]) != 0 {
			return errors.New("unsupported SAMP coding")
		}

		flags := graoumfWord(data[30:])
		stereo, pingPong = flags&1 != 0, flags&2 != 0
		bits, pan, volume, fine = graoumfWord(data[34:]), graoumfWord(data[32:]), graoumfWord(data[50:]), graoumfWord(data[52:])
		rate, fields, loopType, pcm = uint32(graoumfWord(data[36:])), data[38:], -1, data[legacySize:]
	}

	if bits != 8 && bits != 16 || rate > 0x3fffffff {
		return errors.New("invalid sample resolution or frequency")
	}

	if pan > 0 && pan <= graoumfMaxPan {
		header.DefaultPan = itfile.SamplePanValue(0x80 | graoumfPan64(pan))
	}

	header.GlobalVolume = itfile.Volume(min(volume/4, 64))
	header.C5Speed = graoumfRate(rate*2, int16(fine))
	if !littleEndian {
		header.ConvertFlags |= itfile.ConvertFlagBigEndian
	}

	unit := uint32(1)
	if bits == 16 {
		header.Flags |= itfile.SampleFlag16Bit
		if !modern {
			unit = 2
		}
	}

	if binary.BigEndian.Uint32(fields)%unit != 0 {
		return errors.New("partial PCM frame")
	}

	if err := graoumfSampleBounds(header, fields, unit, loopType); err != nil {
		return err
	}

	if pingPong && header.Flags.IsLoopEnabled() {
		header.Flags |= itfile.SampleFlagPingPongLoop
	}

	width := bits / 8
	stride := width
	if stereo {
		stride *= 2
	}

	if uint64(header.Length)*uint64(stride)+uint64(filenameLen) > uint64(len(pcm)) {
		return io.ErrUnexpectedEOF
	}

	size := int(header.Length) * stride
	copy(header.Filename[:], pcm[size:size+filenameLen])
	sample.Data = pcm[:size:size]
	if stereo {
		header.Flags |= itfile.SampleFlagStereo
		sample.Data = make([]byte, size)
		for pos := 0; pos < size; pos += stride {
			copy(sample.Data[pos/2:], pcm[pos:pos+width])
			copy(sample.Data[size/2+pos/2:], pcm[pos+width:pos+stride])
		}
	}

	return nil
}
