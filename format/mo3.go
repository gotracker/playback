package format

import (
	"bufio"
	"fmt"
	"io"
	"math"

	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/song"
)

func readMO3(reader io.Reader, features []feature.Feature) (song.Data, error) {
	input := bufio.NewReader(reader)
	music, err := mo3ReadMusic(input)
	if err != nil {
		return nil, fmt.Errorf("MO3 music: %w", err)
	}

	if err := music.readBank(input); err != nil {
		return nil, fmt.Errorf("MO3 bank: %w", err)
	}

	switch music.dialect {
	case mo3S3M:
		return music.s3m(features)
	case mo3XM, mo3MTM:
		return music.xm(features)
	case mo3IT:
		return music.it(features)
	case mo3MOD:
		return music.mod(features)
	default:
		return nil, fmt.Errorf("unsupported MO3 dialect %#x", music.dialect)
	}
}

func (music *mo3Music) preamp() byte {
	value := int(int8(music.header[21]))
	if value < 0 {
		return byte(max(0, value+52))
	}

	return byte(min(128, int(math.Exp(float64(value)*3.1/20))+51))
}
