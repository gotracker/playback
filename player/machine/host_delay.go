package machine

import "github.com/gotracker/playback/mixing"

type frameDelay struct {
	frames         []mixing.StereoFrame
	index, pending int
}

func (delay *frameDelay) reset() {
	clear(delay.frames)
	delay.index, delay.pending = 0, 0
}

func (delay *frameDelay) resize(size int) {
	if len(delay.frames) != size {
		*delay = frameDelay{frames: make([]mixing.StereoFrame, size)}
	}
}

func (delay *frameDelay) shift(sample mixing.StereoFrame) mixing.StereoFrame {
	if len(delay.frames) == 0 {
		return sample
	}

	previous := delay.frames[delay.index]
	delay.frames[delay.index] = sample
	delay.index++
	if delay.index == len(delay.frames) {
		delay.index = 0
	}

	if sample != (mixing.StereoFrame{}) {
		delay.pending = len(delay.frames)
	} else {
		delay.pending = max(0, delay.pending-1)
	}

	return previous
}

func (delay *frameDelay) apply(block []mixing.StereoFrame, size int) {
	delay.resize(size)
	if size == 0 {
		return
	}

	for index, sample := range block {
		block[index] = delay.shift(sample)
	}
}

func (rack *echoSlots) alignInputs(output *mixing.StereoMixer, samples, rate int) {
	var master *echoSlot
	for _, slot := range rack.slots {
		if slot == nil {
			continue
		}

		slot.inputLatency, slot.outputLatency, slot.returnDelay = 0, 0, 0
		slot.latencyTarget = nil
	}

	latency := 0
	for number, slot := range rack.slots {
		if slot == nil {
			continue
		}

		if slot == master {
			master = nil
		}

		if dest := slot.mix.Output - 0x80 + 1; slot.mix.Output >= 0x80 && dest > uint32(number) && dest < uint32(len(rack.slots)) {
			slot.latencyTarget = rack.slots[dest]
		}

		if slot.latencyTarget == nil {
			slot.latencyTarget = master
		}

		if slot.mix.Flags&1 != 0 {
			slot.inputLatency = max(slot.inputLatency, latency)
			latency = 0
			master = slot.latencyTarget
		}

		slot.outputLatency = slot.inputLatency
		if source, ok := slot.processor.(interface{ LatencyFrames() int }); ok && slot.mix.Flags&2 == 0 {
			slot.outputLatency += min(rate*10-slot.inputLatency, max(0, source.LatencyFrames()))
		}

		if target := slot.latencyTarget; target != nil {
			target.inputLatency = max(target.inputLatency, slot.outputLatency)
		} else {
			latency = max(latency, slot.outputLatency)
		}
	}

	for index := len(rack.slots) - 1; index >= 0; index-- {
		slot := rack.slots[index]
		if slot == nil {
			continue
		}

		target := latency
		if slot.latencyTarget != nil {
			target = slot.latencyTarget.inputLatency
		}

		slot.returnDelay = max(0, target-slot.outputLatency)
		if slot.mix.Flags&1 != 0 {
			latency = slot.inputLatency
		}

		for _, path := range slot.paths {
			if !path.active && path.inputDelay.pending == 0 {
				continue
			}

			path.begin(samples, rack.rate, path.separation, output)
			path.inputDelay.apply(path.bus.Frames, slot.inputLatency)
		}
	}

	rack.masterDelay.apply(output.Frames, latency)
}
