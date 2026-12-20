package convolution

import (
	"errors"
	"fmt"
	"math"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
	"gonum.org/v1/gonum/dsp/fourier"
)

const block = 128

type spectrum [block + 1]complex128

type lane struct {
	head      []float64
	length    int
	remaining int
	history   [block * 2]float64
	position  int
	late      [block]float64
	overlap   [block]float64
	impulse   []spectrum
	inputs    []spectrum
	cursor    int
	filled    int
}

type processor struct {
	lanes   []lane
	tail    int
	fft     *fourier.FFT
	samples [block * 2]float64
	sum     spectrum
}

func New(impulses ...[]volume.Volume) mixing.BusEffect {
	return func(channels int) (mixing.BusProcessor, error) {
		if len(impulses) != 1 && len(impulses) != channels {
			return nil, fmt.Errorf("convolution: expected one response or %d channels",
				channels)
		}
		effect := &processor{lanes: make([]lane, channels)}
		for channel := range channels {
			response := impulses[channel%len(impulses)]
			if len(response) == 0 {
				return nil, errors.New("convolution: empty impulse response")
			}

			for _, sample := range response {
				if math.IsNaN(float64(sample)) || math.IsInf(float64(sample), 0) {
					return nil, errors.New("convolution: non-finite impulse response")
				}
			}

			effect.tail = max(effect.tail, len(response)-1)
			current := &effect.lanes[channel]
			current.length = len(response)
			current.head = make([]float64, min(len(response), block))
			for index := range current.head {
				current.head[index] = float64(response[index])
			}

			if len(response) <= block {
				continue
			}

			if effect.fft == nil {
				effect.fft = fourier.NewFFT(2 * block)
			}

			current.inputs = make([]spectrum, (len(response)-1)/block)
			if channel > 0 && len(impulses) == 1 {
				current.impulse = effect.lanes[0].impulse
				continue
			}

			current.impulse = make([]spectrum, len(current.inputs))
			for part := range current.impulse {
				start := (part + 1) * block
				clear(effect.samples[:])
				for index, sample := range response[start:min(start+block, len(response))] {
					effect.samples[index] = float64(sample) / (2 * block)
				}
				effect.fft.Coefficients(current.impulse[part][:], effect.samples[:])
			}
		}

		return effect, nil
	}
}

func (effect *processor) TailFrames() int { return effect.tail }

func (effect *processor) Process(frames []volume.StaticMatrix) {
	for channel := range effect.lanes {
		current := &effect.lanes[channel]
		for index := range frames {
			pos := current.position
			input := float64(frames[index][channel])
			current.history[pos], current.history[block+pos] = input, input
			if input != 0 {
				current.remaining = current.length
			}

			if current.remaining > 0 {
				current.remaining--
				output := current.late[pos]
				for tap, weight := range current.head {
					output += current.history[block+pos-tap] * weight
				}

				frames[index][channel] = volume.Volume(output)
			}

			current.position++
			if current.position == block {
				current.position = 0
				if len(current.inputs) != 0 {
					effect.nextPartition(current)
				}
			}
		}
	}
}

func (effect *processor) nextPartition(current *lane) {
	if current.remaining == 0 {
		if current.filled != 0 {
			current.filled, current.cursor = 0, 0
			clear(current.late[:])
			clear(current.overlap[:])
		}

		return
	}

	copy(effect.samples[:block], current.history[:block])
	clear(effect.samples[block:])
	effect.fft.Coefficients(current.inputs[current.cursor][:], effect.samples[:])
	current.filled = min(current.filled+1, len(current.inputs))
	clear(effect.sum[:])
	input := current.cursor
	for part := range current.filled {
		for bin := range effect.sum {
			effect.sum[bin] += current.inputs[input][bin] * current.impulse[part][bin]
		}

		input--
		if input < 0 {
			input = len(current.inputs) - 1
		}
	}

	current.cursor = (current.cursor + 1) % len(current.inputs)
	effect.fft.Sequence(effect.samples[:], effect.sum[:])
	for index := range block {
		current.late[index] = effect.samples[index] + current.overlap[index]
		current.overlap[index] = effect.samples[block+index]
	}
}
