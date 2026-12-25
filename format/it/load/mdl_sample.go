package load

import (
	"bytes"
	"errors"
	"io"
	"math"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
)

const (
	mdlModern   = 0x10
	mdlWide     = 1
	mdlPingPong = 2
	mdlPacked   = 0x0c
)

func readMDLSamples(version byte, info, data []byte, remaining *uint64) (map[byte]itfile.FullSample, error) {
	samples := make(map[byte]itfile.FullSample)
	if info == nil && len(data) == 0 {
		return samples, nil
	}

	src, pcm := amsReader{data: info}, amsReader{data: data}
	for range src.u8() {
		number := src.u8()
		if _, duplicate := samples[number]; number == 0 || duplicate {
			return nil, errors.New("MDL: invalid sample number")
		}

		var sample itfile.FullSample
		header := &sample.Header
		copy(header.Name[:], src.take(32))
		copy(header.Filename[:], src.take(8))
		var rate uint32
		if version < mdlModern {
			rate = uint32(src.u16())
		} else {
			rate = src.u32()
		}

		size, start, length := src.u32(), src.u32(), src.u32()
		level, flags := src.u8(), src.u8()
		if src.err != nil {
			return nil, src.err
		}

		if uint64(size) > *remaining || rate > math.MaxInt32/2 {
			return nil, errors.New("MDL: invalid sample size or frequency")
		}

		*remaining -= uint64(size)
		header.C5Speed = rate * 2
		header.Flags = itfile.SampleFlagSampleExists
		header.ConvertFlags = itfile.ConvertFlagSignedSamples
		header.Volume, header.GlobalVolume = 64, 64
		if version < mdlModern {
			header.Volume = itfile.Volume((int(level) + 2) / 4)
		}

		width := uint32(1)
		if flags&mdlWide != 0 {
			if size%2 != 0 {
				return nil, errors.New("MDL: partial 16-bit sample")
			}

			width = 2
			header.Flags |= itfile.SampleFlag16Bit
		}

		header.Length = size / width
		if length != 0 && start < size {
			header.LoopBegin = start / width
			header.LoopEnd = (start + min(length, size-start)) / width
			header.Flags |= itfile.SampleFlagUseLoop
			if flags&mdlPingPong != 0 {
				header.Flags |= itfile.SampleFlagPingPongLoop
			}
		}

		if size != 0 && flags&mdlPacked != 0 {
			block := pcm.take(int(pcm.u32()))
			var err error
			sample.Data, err = unpackMDL(block, int(header.Length), int(width))
			if err != nil {
				return nil, err
			}
		} else {
			sample.Data = pcm.take(int(size))
		}

		if pcm.err != nil {
			return nil, pcm.err
		}

		samples[number] = sample
	}

	return samples, src.err
}

func unpackMDL(block []byte, frames, width int) ([]byte, error) {
	minBits := 5 + 8*(width-1)
	if len(block) < 4 || uint64(frames)*uint64(minBits) > uint64(len(block))*8 {
		return nil, io.ErrUnexpectedEOF
	}

	reader := bytes.NewReader(block)
	var available, buffer uint32
	var err error
	read := func(count int8) byte {
		var value uint32
		value, err = itReadbits(count, reader, &available, &buffer)
		return byte(value)
	}

	pcm := make([]byte, frames*width)
	var high byte
	for frame := range frames {
		if width == 2 {
			pcm[frame*width] = read(8)
		}

		negative := read(1) != 0
		var delta byte
		if read(1) != 0 {
			delta = read(3)
		} else {
			delta = 8
			for read(1) == 0 {
				if err != nil || delta >= 248 {
					return nil, errors.New("MDL: invalid packed delta")
				}

				delta += 16
			}

			delta += read(4)
		}

		if err != nil {
			return nil, io.ErrUnexpectedEOF
		}

		if negative {
			delta = ^delta
		}

		high += delta
		pcm[(frame+1)*width-1] = high
	}

	return pcm, nil
}
