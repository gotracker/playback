package format

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"math/bits"
)

const (
	mo3BankLimit    = 64 << 20
	mo3Wide         = 0x01
	mo3Loop         = 0x10
	mo3PingPong     = 0x20
	mo3Stereo       = 0x400
	mo3Codec        = 0xf000
	mo3MPEG         = 0x1000
	mo3Delta        = 0x2000
	mo3Vorbis       = 0x3000
	mo3Predict      = 0x4000
	mo3SharedVorbis = 0x7000
	mo3AdLib        = 0x8000
)

type mo3Sample struct {
	mo3Record
	flags      uint16
	frames     uint32
	packed     int32
	shared     int
	chunk, pcm []byte
}

func (sample *mo3Sample) width() int {
	return 1 + int(sample.flags&mo3Wide)
}

func (sample *mo3Sample) channels() int {
	if sample.flags&mo3Stereo != 0 {
		return 2
	}

	return 1
}

func (sample *mo3Sample) frequency(music *mo3Music) uint32 {
	rate := mo3LE.Uint32(sample.header)
	if music.version < 5 && music.flags&mo3Linear != 0 {
		value := 8363 * math.Exp2(float64(int32(rate+1408))/1536)
		return uint32(min(math.Round(value), math.MaxUint32))
	}

	return rate
}

func (music *mo3Music) readBank(reader io.Reader) error {
	encoded, decoded := int64(mo3BankLimit), int64(mo3BankLimit)
	for number := range music.samples {
		sample := &music.samples[number]
		if sample.packed < 0 {
			index := number + int(sample.packed)
			if index < 0 {
				return errMO3
			}

			source := &music.samples[index]
			sample.frames = source.frames
			const waveform = mo3Wide | mo3Stereo | mo3Codec
			sample.flags = sample.flags&^waveform | source.flags&waveform
		}

		length := int64(sample.frames) * int64(sample.width()*sample.channels())
		if sample.flags&mo3Codec == mo3AdLib {
			length = 12
		}

		decoded -= length
		if decoded < 0 {
			return fmt.Errorf("MO3 sample %d exceeds decoded bank limit", number+1)
		}

		if sample.packed < 0 {
			continue
		}

		size := int64(sample.packed)
		if sample.flags&mo3Codec == 0 && size == 0 {
			size = length
		}

		encoded -= size
		if encoded < 0 || size == 0 && length != 0 {
			return errMO3
		}

		chunk, err := io.ReadAll(io.LimitReader(reader, size))
		if err != nil {
			return err
		}

		if int64(len(chunk)) != size {
			return io.ErrUnexpectedEOF
		}

		sample.chunk = chunk
	}

	for number := range music.samples {
		sample := &music.samples[number]
		if sample.packed < 0 {
			sample.pcm = music.samples[number+int(sample.packed)].pcm
			continue
		}

		if err := sample.decode(music, number); err != nil {
			return fmt.Errorf("MO3 sample %d: %w", number+1, err)
		}
	}

	return nil
}

func (sample *mo3Sample) decode(music *mo3Music, number int) error {
	codec := sample.flags & mo3Codec
	if codec == mo3AdLib {
		if len(sample.chunk) < 12 || music.dialect != mo3S3M {
			return errMO3
		}

		sample.pcm = sample.chunk[:12]
		return nil
	}

	if sample.frames == 0 {
		return nil
	}

	points := int(sample.frames) * sample.channels()
	switch codec {
	case 0:
		if len(sample.chunk) != points*sample.width() {
			return errMO3
		}

		sample.pcm = sample.chunk
	case mo3Delta, mo3Predict:
		if points > len(sample.chunk)*4 {
			return io.ErrUnexpectedEOF
		}

		sample.pcm = make([]byte, points*sample.width())
		return sample.unpackDelta(codec == mo3Predict)
	case mo3MPEG, mo3Vorbis, mo3SharedVorbis:
		return sample.decodeAudio(music, number)
	default:
		return fmt.Errorf("unsupported MO3 sample codec %#x", codec)
	}

	return nil
}

func (sample *mo3Sample) unpackDelta(predict bool) error {
	stream := mo3Bits{src: bytes.NewReader(sample.chunk)}
	width := sample.width()
	depth := width * 8
	suffix := depth / 2
	sign := 1 << (depth - 1)
	var base, previous int
	for pos := 0; pos < len(sample.pcm); pos += width {
		group := 1
		if width == 2 && suffix < 5 {
			group = 2
		}

		var code int
		for {
			code = code<<group | stream.take(group)
			if code >= 1<<(depth-suffix) {
				return errMO3
			}

			if stream.take(1) == 0 {
				break
			}
		}

		code = code<<suffix | stream.take(suffix)
		if stream.err != nil {
			return io.ErrUnexpectedEOF
		}

		suffix = (suffix + max(1, bits.Len(uint(code))-1)) / 2
		delta := code >> 1
		if code&1 == 0 {
			delta = ^delta
		}

		value := (base+delta+sign)&(2*sign-1) - sign
		sample.pcm[pos] = byte(value)
		if width == 2 {
			sample.pcm[pos+1] = byte(value >> 8)
		}

		base = value
		if predict {
			base = max(-sign, min(sign-1, 2*value+(delta>>1)-previous))
			previous = value
		}
	}

	return nil
}
