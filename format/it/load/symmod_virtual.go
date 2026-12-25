package load

import (
	"encoding/binary"
	"errors"
	"math"
)

func (sample *symMODSample) render(fields []byte, bank []symMODSample, prepare func(int) error, boost int, remaining, work *int) error {
	const limit = 20
	word := binary.BigEndian.Uint16
	version, count, size := word(fields[6:]), int(word(fields[14:])), word(fields[18:])
	if word(fields[12:]) != 0 || word(fields[16:]) != limit || count < 1 || count > limit {
		return errors.New("SymMOD: invalid ViRT header")
	}

	if version == 1 && count == 2 && size == 10 {
		return sample.transwave(fields[20:], bank, prepare, remaining)
	}

	if version != 0 || size != symMODEventSize {
		return errors.New("SymMOD: unsupported virtual instrument")
	}

	queue := fields[140]&2 != 0
	gain := float64(boost) / 10000
	if !queue {
		gain /= float64(count)
	}

	var increments [limit]float64
	var lengths [limit]int
	var total int
	for index := range count {
		event := fields[20+index*symMODEventSize:]
		slot := int(event[3])
		if err := prepare(slot); err != nil {
			return err
		}

		source := bank[slot]
		if int8(event[1]) < 0 || len(source.pcm) == 0 {
			return errors.New("SymMOD: missing virtual source")
		}

		if index == 0 {
			sample.downsample += source.downsample
		}

		pitch := float64(int(event[1])-int(fields[21])) / 12
		if fine := event[2]; fine >= 242 && fine <= 247 {
			pitch += [...]float64{-4, 4, -2, 2, -1, 1}[fine-242] / 96
		}

		increments[index] = math.Exp2(pitch) * float64(source.rate) / float64(bank[fields[23]].rate)
		frames := math.Round(float64(len(source.pcm)) / increments[index])
		if !queue && index > 0 {
			frames = min(frames, float64(total))
		}

		if frames > float64(*work) {
			return errors.New("SymMOD: excessive virtual mixing")
		}

		lengths[index] = int(frames)
		*work -= lengths[index]
		if queue || index == 0 {
			total += lengths[index]
		}
	}

	if total == 0 || total > *remaining {
		return errors.New("SymMOD: invalid virtual sample length")
	}

	*remaining -= total
	sample.name = "Virtual"
	sample.pcm = make([]int16, total)
	var start int
	for index := range count {
		source := bank[fields[23+index*symMODEventSize]].pcm
		for frame := range lengths[index] {
			value := symMODInterpolate(source, float64(frame)*increments[index])
			mixed := int(sample.pcm[start+frame]) + int(math.Round(value*gain))
			sample.pcm[start+frame] = int16(min(max(mixed, math.MinInt16), math.MaxInt16))
		}

		if queue {
			start += lengths[index]
		}
	}

	return nil
}

func symMODInterpolate(pcm []int16, position float64) float64 {
	frame := min(int(position), len(pcm)-1)
	first, second := float64(pcm[frame]), float64(pcm[min(frame+1, len(pcm)-1)])
	return first + (second-first)*(position-float64(frame))
}

func (sample *symMODSample) transwave(points []byte, bank []symMODSample, prepare func(int) error, remaining *int) error {
	const cycles, oversample = 80, 4
	var loops [2][]int16
	for index := range loops {
		point := points[index*16:]
		slot := int(binary.BigEndian.Uint16(point))
		if err := prepare(slot); err != nil {
			return err
		}

		pcm := bank[slot].pcm
		start := symMODFraction(len(pcm), binary.BigEndian.Uint32(point[4:]))
		length := symMODFraction(len(pcm), binary.BigEndian.Uint32(point[8:]))
		loops[index] = pcm[start:min(start+length, len(pcm))]
	}

	if len(loops[0]) == 0 || len(loops[1]) == 0 || len(loops[0]) > *remaining/(cycles*oversample) {
		return errors.New("SymMOD: invalid transwave length")
	}

	period := len(loops[0]) * oversample
	sample.name = "Transwave"
	sample.pcm = make([]int16, period*cycles)
	*remaining -= len(sample.pcm)
	for frame := range period {
		phase := float64(frame) / float64(period)
		first := symMODInterpolate(loops[0], phase*float64(len(loops[0])))
		second := symMODInterpolate(loops[1], phase*float64(len(loops[1])))
		for offset := frame; offset < len(sample.pcm); offset += period {
			fraction := float64(offset) / float64(len(sample.pcm))
			sample.pcm[offset] = int16(math.Round(first + fraction*(second-first)))
		}
	}

	return nil
}
