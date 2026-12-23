package mixing

const offsetBlockSize = 512

type SampleOffsets struct {
	carry     offsetPair
	ends      []sampleEnd
	period    int
	remaining int
}

func (offsets *SampleOffsets) SetRenderPeriod(period, phase int) {
	offsets.period = period
	offsets.remaining = period - phase
}

func (offsets *SampleOffsets) Active() bool {
	return offsets.carry != (offsetPair{}) || len(offsets.ends) != 0
}

func (offsets *SampleOffsets) Pending() int {
	peak := max(offsets.carry[0], -offsets.carry[0], offsets.carry[1], -offsets.carry[1])
	frames := 0
	for peak > 0 {
		step := (peak + 255) / 256
		count := (peak - (step-1)*256 + step - 1) / step
		peak -= count * step
		frames += int(count)
	}

	return frames
}

func (offsets *SampleOffsets) Add(frame int, value StereoFrame) {
	units := offsetPair{int64(value[0] * MixScale), int64(value[1] * MixScale)}
	if frame == 0 {
		offsets.carry[0] += units[0]
		offsets.carry[1] += units[1]
	} else if units != (offsetPair{}) {
		offsets.ends = append(offsets.ends, sampleEnd{frame, units})
	}
}

func (offsets *SampleOffsets) MixStem(stem MixBuffer) {
	offsets.mix(nil, stem, nil)
}

func (offsets *SampleOffsets) mix(dst []StereoFrame, stem MixBuffer, integer []mixFrame) {
	for index := range stem {
		stem[index].Channels = 2
	}

	samples := max(len(dst), len(stem))
	remaining := offsets.remaining
	for start := 0; start < samples; {
		end := min(start+offsetBlockSize, samples)
		if remaining > 0 {
			end = start + min(end-start, remaining)
			remaining -= end - start
			if remaining == 0 {
				remaining = offsets.period
			}
		}

		offsets.carry.mix(start, end, dst, stem, integer)
		for _, event := range offsets.ends {
			if event.frame >= start && (event.frame < end || end == samples && event.frame == end) {
				event.value.mix(event.frame, end, dst, stem, integer)
				offsets.carry[0] += event.value[0]
				offsets.carry[1] += event.value[1]
			}
		}

		start = end
	}

	offsets.ends = offsets.ends[:0]
}
