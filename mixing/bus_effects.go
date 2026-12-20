package mixing

import (
	"errors"
	"math"
	"time"

	"github.com/gotracker/playback/mixing/volume"
)

func Reverb(sampleRate int, decay time.Duration) BusEffect {
	return func(channels int) (BusProcessor, error) {
		length := float64(sampleRate) * decay.Seconds()
		if sampleRate <= 0 || decay < 50*time.Millisecond || length < 1 || length >= float64(math.MaxInt) {
			return nil, errors.New("invalid reverb settings")
		}

		room := &busReverb{tail: int(length), lanes: make([]reverbLane, channels)}
		for channel := range room.lanes {
			for index, base := range [...]int{1493, 1601, 1747, 1867} {
				size := max(1, int(math.Round(float64(base+channel*23)*float64(sampleRate)/48000)))
				room.lanes[channel].lines[index] = reflection{
					line:     make([]volume.Volume, size),
					feedback: volume.Volume(.5 * math.Pow(0.001, float64(size)/length)),
				}
			}
		}

		return room, nil
	}
}

type reflection struct {
	line     []volume.Volume
	cursor   int
	feedback volume.Volume
}

type reverbLane struct {
	lines     [4]reflection
	remaining int
}

type busReverb struct {
	lanes []reverbLane
	tail  int
}

func (room *busReverb) TailFrames() int { return room.tail }

func (room *busReverb) Process(frames []volume.StaticMatrix) {
	for index, input := range frames {
		for channel := range room.lanes {
			current := &room.lanes[channel]
			if input[channel] != 0 {
				current.remaining = room.tail
			} else if current.remaining == 0 {
				continue
			} else {
				current.remaining--
			}

			lines := &current.lines
			var taps [4]volume.Volume
			for lane := range lines {
				delay := &lines[lane]
				taps[lane] = delay.line[delay.cursor]
			}

			feedback := [4]volume.Volume{
				taps[0] + taps[1] + taps[2] + taps[3],
				taps[0] - taps[1] + taps[2] - taps[3],
				taps[0] + taps[1] - taps[2] - taps[3],
				taps[0] - taps[1] - taps[2] + taps[3],
			}

			frames[index][channel] = feedback[0] * 0.5
			for lane := range lines {
				delay := &lines[lane]
				delay.line[delay.cursor] = input[channel]*0.5 + feedback[lane]*delay.feedback
				delay.cursor++
				if delay.cursor == len(delay.line) {
					delay.cursor = 0
				}

				if current.remaining == 0 {
					clear(delay.line)
				}
			}
		}
	}
}

func Delay(spacing, repeats int, decay volume.Volume) BusEffect {
	return func(channels int) (BusProcessor, error) {
		if spacing <= 0 || repeats <= 0 || spacing > math.MaxInt/repeats || !(decay >= -1 && decay <= 1) {
			return nil, errors.New("invalid delay settings")
		}

		return &busDelay{
			channels: channels, spacing: spacing, decay: decay,
			history: make([]volume.StaticMatrix, spacing*repeats),
		}, nil
	}
}

type busDelay struct {
	channels int
	spacing  int
	cursor   int
	decay    volume.Volume
	history  []volume.StaticMatrix
}

func (delay *busDelay) TailFrames() int { return len(delay.history) }

func (delay *busDelay) Process(frames []volume.StaticMatrix) {
	for index, input := range frames {
		var wet volume.StaticMatrix
		for offset := 0; offset < len(delay.history); offset += delay.spacing {
			past := delay.history[(delay.cursor+offset)%len(delay.history)]
			for channel := range delay.channels {
				wet[channel] = past[channel] + wet[channel]*delay.decay
			}
		}

		delay.history[delay.cursor] = input
		delay.cursor = (delay.cursor + 1) % len(delay.history)
		frames[index] = wet
	}
}
