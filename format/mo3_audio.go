package format

import (
	"bytes"
	"io"
	"math"

	"github.com/gotracker/playback/format/common"
	"github.com/hajimehoshi/go-mp3"
	"github.com/jfreymuth/oggvorbis"
)

func (sample *mo3Sample) decodeAudio(music *mo3Music, number int) (err error) {
	defer func() {
		if recover() != nil {
			err = errMO3
		}
	}()

	delay := int(mo3LE.Uint16(sample.header[39:]))
	if sample.flags&mo3Codec == mo3MPEG {
		return sample.decodeMP3(delay)
	}

	var prefix []byte
	if sample.shared != 0 {
		owner := number + sample.shared
		if owner < 0 || owner >= len(music.samples) || delay == 0 || delay > len(music.samples[owner].chunk) {
			return errMO3
		}

		prefix = music.samples[owner].chunk[:delay]
	}

	channels, frames := sample.channels(), int(sample.frames)
	stream := func() io.Reader {
		return io.MultiReader(bytes.NewReader(prefix), bytes.NewReader(sample.chunk))
	}

	if !common.ValidVorbisHeaders(stream(), channels, false) {
		return errMO3
	}

	decoder, err := oggvorbis.NewReader(stream())
	if err != nil {
		return err
	}

	if decoder.Channels() != channels || decoder.SampleRate() <= 0 {
		return errMO3
	}

	sample.pcm = make([]byte, frames*channels*sample.width())
	var block [2048]float32
	for offset := 0; offset < frames; {
		count, err := decoder.Read(block[:min(len(block), (frames-offset)*channels)])
		if err != nil && err != io.EOF {
			return err
		}

		if count == 0 || count%channels != 0 {
			return io.ErrUnexpectedEOF
		}

		for index, value := range block[:count] {
			pos := (index%channels)*frames + offset + index/channels
			if sample.width() == 2 {
				point := int(math.Round(float64(value) * 32768))
				mo3LE.PutUint16(sample.pcm[pos*2:], uint16(max(-32768, min(32767, point))))
			} else {
				point := int(math.Round(float64(value) * 128))
				sample.pcm[pos] = byte(max(-128, min(127, point)))
			}
		}

		offset += count / channels
	}

	return nil
}

func (sample *mo3Sample) decodeMP3(delay int) error {
	if bytes.HasPrefix(sample.chunk, []byte("ID3")) {
		if len(sample.chunk) < 10 {
			return io.ErrUnexpectedEOF
		}

		var size int
		for _, value := range sample.chunk[6:10] {
			if value >= 128 {
				return errMO3
			}

			size = size<<7 | int(value)
		}

		if size > len(sample.chunk)-10 {
			return io.ErrUnexpectedEOF
		}
	}

	decoder, err := mp3.NewDecoder(bytes.NewBuffer(sample.chunk))
	if err != nil {
		return err
	}

	channels, frames := sample.channels(), int(sample.frames)
	if delay%(2*channels) != 0 {
		return errMO3
	}

	if _, err := io.CopyN(io.Discard, decoder, int64(delay*2/channels)); err != nil {
		return err
	}

	sample.pcm = make([]byte, frames*channels*sample.width())
	var block [4096]byte
	for offset := 0; offset < frames; {
		count := min(len(block)/4, frames-offset)
		if _, err := io.ReadFull(decoder, block[:count*4]); err != nil {
			return err
		}

		for lane := range channels {
			for frame := range count {
				pos := lane*frames + offset + frame
				source := frame*4 + lane*2
				if sample.width() == 2 {
					copy(sample.pcm[pos*2:], block[source:source+2])
				} else {
					sample.pcm[pos] = block[source+1]
				}
			}
		}

		offset += count
	}

	return nil
}
