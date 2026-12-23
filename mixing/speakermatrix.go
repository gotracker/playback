package mixing

import (
	"fmt"
	"math"
	"slices"

	"github.com/gotracker/playback/mixing/volume"
)

type SpeakerMatrix struct {
	channels    int
	taps        []speakerTap
	bass, alpha volume.Volume
	frames      []volume.Volume
}

func SpeakerCount(layout string) int {
	switch layout {
	case "mono":
		return 1
	case "stereo", "headphones":
		return 2
	case "quad":
		return 4
	case "5.1":
		return 6
	case "7.1":
		return 8
	}

	return 0
}

func SpeakerMask(channels int) uint32 {
	switch channels {
	case 1:
		return 0x4
	case 2:
		return 0x3
	case 4:
		return 0x33
	case 6:
		return 0x3f
	case 8:
		return 0x63f
	}

	return 0
}

func NewSpeakerMatrix(widths []int, channels, rate int, headphones, bass bool) (*SpeakerMatrix, error) {
	if SpeakerMask(channels) == 0 || rate <= 0 || len(widths) == 0 || headphones && channels != 2 || bass && channels < 6 {
		return nil, fmt.Errorf("invalid speaker configuration: %d outputs at %d Hz", channels, rate)
	}
	count, mono := 0, 0
	for _, width := range widths {
		if width != 1 && width != 2 {
			return nil, fmt.Errorf("invalid card width %d",
				width)
		}

		count += width
		if width == 1 {
			mono++
		}
	}

	matrix := &SpeakerMatrix{channels: channels}
	if bass {
		matrix.alpha = volume.Volume(1 - math.Exp(-2*math.Pi*120/float64(rate)))
	}

	var levels [8]volume.Volume
	nextPair, pending := 0, -1
	for card, width := range widths {
		input := nextPair
		switch {
		case width == 2:
			nextPair += 2
		case pending >= 0:
			input, pending = pending, -1
			mono--
		case mono == 1:
			input = count - 1
		default:
			pending = nextPair + 1
			nextPair += 2
			mono--
		}

		for lane := range width {
			gains := speakerGains(input+lane, count, channels, headphones)
			for speaker, gain := range gains[:channels] {
				if gain == 0 {
					continue
				}

				levels[speaker] += gain
				matrix.taps = append(matrix.taps, speakerTap{card, lane, speaker, gain})
			}
		}
	}

	for index := range matrix.taps {
		tap := &matrix.taps[index]
		tap.gain /= max(1, levels[tap.speaker])
	}

	return matrix, nil
}

func speakerGains(input, count, channels int, headphones bool) [8]volume.Volume {
	var gains [8]volume.Volume
	if channels == 1 || count == 1 {
		for speaker := range channels {
			if channels < 6 || speaker != 3 {
				gains[speaker] = 1
			}
		}

		return gains
	}

	side := input % 2
	center := count%2 == 1 && input == count-1
	if channels == 2 {
		gains[side] = 1
		if headphones {
			gains[1-side] = 0.2
		}

		if center {
			gains[0], gains[1] = 0.5, 0.5
		}

		return gains
	}

	back := 4
	if channels == 4 {
		back = 2
	}

	switch {
	case center:
		if channels == 4 {
			gains[0], gains[1] = 0.5, 0.5
		} else {
			gains[2] = 1
		}

	case input < 2:
		gains[side] = 1
		if channels >= 6 && count%2 == 0 {
			gains[2] = 0.5
		}

		if count < 4 {
			gains[back+side] = 0.5
		}

		if channels == 8 && count < 6 {
			gains[6+side] = 0.5
		}

	case channels == 8 && input >= 4:
		gains[6+side] = 1
	default:
		gains[back+side] = 1
		if channels == 8 && count < 6 {
			gains[6+side] = 0.5
		}
	}

	return gains
}

func (matrix *SpeakerMatrix) MixSeparated(cards [][]StereoFrame, frames int, separation float32) []volume.Volume {
	samples := matrix.Mix(cards, frames)
	if separation == 1 || matrix.channels == 1 {
		return samples
	}

	width := newStereoWidth(separation)
	for start := 0; start < len(samples); start += matrix.channels {
		for lane := 0; lane < matrix.channels; lane += 2 {
			if lane == 2 && matrix.channels >= 6 {
				continue
			}

			index := start + lane
			samples[index], samples[index+1] = width.apply(samples[index], samples[index+1])
		}
	}

	return samples
}

func (matrix *SpeakerMatrix) Mix(cards [][]StereoFrame, frames int) []volume.Volume {
	channels := matrix.channels
	samples := frames * channels
	matrix.frames = slices.Grow(matrix.frames[:0], samples)[:samples]
	clear(matrix.frames)
	for _, tap := range matrix.taps {
		output := tap.speaker
		for _, pair := range cards[tap.card][:frames] {
			matrix.frames[output] += pair[tap.lane] * tap.gain
			output += channels
		}
	}

	if matrix.alpha != 0 {
		for offset := 0; offset < samples; offset += channels {
			frame := matrix.frames[offset : offset+channels]
			var sum volume.Volume
			for _, sample := range frame {
				sum += sample
			}

			matrix.bass += matrix.alpha * (sum/volume.Volume(channels-1) - matrix.bass)
			frame[3] = matrix.bass
		}
	}

	return matrix.frames
}
