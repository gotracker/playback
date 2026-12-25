package load

import (
	"encoding/binary"
	"errors"
	"io"

	itfile "github.com/gotracker/goaudiofile/music/tracked/it"
)

func itpWave(raw []byte, remaining *uint64) (itfile.FullSample, error) {
	var sample itfile.FullSample
	if len(raw) < 12 || string(raw[8:12]) != "WAVE" {
		return sample, errors.New("invalid ITP WAVE instrument")
	}

	order := binary.LittleEndian
	size := order.Uint32(raw[4:])
	if size < 4 || size > uint32(len(raw)-8) {
		return sample, io.ErrUnexpectedEOF
	}

	var format, pcm, sampler []byte
	for chunks := raw[12 : size+8]; len(chunks) > 0; {
		if len(chunks) < 8 {
			return sample, io.ErrUnexpectedEOF
		}

		length := order.Uint32(chunks[4:])
		if length > uint32(len(chunks)-8) {
			return sample, io.ErrUnexpectedEOF
		}

		payload := chunks[8 : length+8]
		switch string(chunks[:4]) {
		case "fmt ":
			format = payload
		case "data":
			pcm = payload
		case "smpl":
			sampler = payload
		}

		chunks = chunks[length+8:]
		if length&1 != 0 && len(chunks) != 0 {
			chunks = chunks[1:]
		}
	}

	if len(format) < 16 || order.Uint16(format) != 1 || len(pcm) == 0 {
		return sample, errors.New("missing or unsupported WAVE PCM")
	}

	channels := int(order.Uint16(format[2:]))
	rate := order.Uint32(format[4:])
	bits := int(order.Uint16(format[14:]))
	if channels < 1 || channels > 2 || rate == 0 || bits != 8 && bits != 16 {
		return sample, errors.New("unsupported WAVE channels, rate or bit depth")
	}

	width := bits / 8
	stride := width * channels
	if int(order.Uint16(format[12:])) != stride || len(pcm)%stride != 0 || uint64(len(pcm)) > *remaining {
		return sample, errors.New("invalid WAVE frame data")
	}

	header := itfile.Sample{GlobalVolume: 64, Volume: 64, Flags: itfile.SampleFlagSampleExists, Length: uint32(len(pcm) / stride), C5Speed: rate}
	copy(header.IMPS[:], "IMPS")
	if bits == 16 {
		header.Flags |= itfile.SampleFlag16Bit
		header.ConvertFlags = itfile.ConvertFlagSignedSamples
	}

	if len(sampler) >= 60 && order.Uint32(sampler[28:]) != 0 {
		mode := order.Uint32(sampler[40:])
		start, end := order.Uint32(sampler[44:]), order.Uint32(sampler[48:])
		if mode <= 1 && start <= end && end < header.Length {
			header.LoopBegin, header.LoopEnd = start, end+1
			header.Flags |= itfile.SampleFlagUseLoop
			if mode == 1 {
				header.Flags |= itfile.SampleFlagPingPongLoop
			}
		}
	}

	if channels == 2 {
		header.Flags |= itfile.SampleFlagStereo
		planes := make([]byte, len(pcm))
		for pos := 0; pos < len(pcm); pos += stride {
			copy(planes[pos/2:], pcm[pos:pos+width])
			copy(planes[len(pcm)/2+pos/2:], pcm[pos+width:pos+stride])
		}

		pcm = planes
	}

	return itpSample(header, pcm, remaining)
}
