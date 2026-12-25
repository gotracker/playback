package load

import (
	"io"

	s3mfile "github.com/gotracker/goaudiofile/music/tracked/s3m"
)

const (
	amfMaxBytes = 64 << 20
	amfMaxCells = 2 << 20
)

func amfBody(reader io.Reader) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(reader, amfMaxBytes+1))
	if err != nil {
		return nil, err
	}

	if len(body) > amfMaxBytes {
		return nil, errInvalidModule
	}

	return body, nil
}

func amfPitch(semitone int) s3mfile.Note {
	if semitone < 0 || semitone >= 108 {
		return 0xff
	}

	return s3mfile.Note(semitone/12<<4 | semitone%12)
}

func amfPCM(raw, name []byte, rate uint32, volume byte, start, end uint32, wide bool) s3mfile.SCRSFull {
	split := func(value uint32) s3mfile.HiLo32 {
		return s3mfile.HiLo32{Lo: uint16(value), Hi: uint16(value >> 16)}
	}

	header := &s3mfile.SCRSDigiplayerHeader{Volume: s3mfile.Volume(min(volume, 64)), C2Spd: split(rate)}
	copy(header.SampleName[:], name)
	length := uint32(len(raw))
	if wide {
		length /= 2
		header.Flags |= s3mfile.SCRSFlags16Bit
	}

	header.Length = split(length)
	if start < end && end <= length {
		header.Flags |= s3mfile.SCRSFlagsLooped
		header.LoopBegin, header.LoopEnd = split(start), split(end)
	}

	var sample s3mfile.SCRSFull
	sample.Head.Type = s3mfile.SCRSTypeDigiplayer
	sample.Ancillary, sample.Sample = header, raw
	return sample
}
