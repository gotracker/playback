package machine

import (
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
)

type frameDelay = delayLine[mixing.StereoFrame]

type delayLine[Sample comparable] struct {
	frames         []Sample
	index, pending int
}

func (delay *delayLine[Sample]) reset() {
	clear(delay.frames)
	delay.index, delay.pending = 0, 0
}

func (delay *delayLine[Sample]) resize(size int) {
	if len(delay.frames) != size {
		*delay = delayLine[Sample]{frames: make([]Sample, size)}
	}
}

func (delay *delayLine[Sample]) shift(sample Sample) Sample {
	if len(delay.frames) == 0 {
		return sample
	}

	previous := delay.frames[delay.index]
	delay.frames[delay.index] = sample
	delay.index++
	if delay.index == len(delay.frames) {
		delay.index = 0
	}

	var silence Sample
	if sample != silence {
		delay.pending = len(delay.frames)
	} else {
		delay.pending = max(0, delay.pending-1)
	}

	return previous
}

func (delay *delayLine[Sample]) apply(block []Sample, size int) {
	delay.resize(size)
	if size == 0 {
		return
	}

	for index, sample := range block {
		block[index] = delay.shift(sample)
	}
}

type stemDelay struct {
	delayLine[volume.StaticMatrix]
	unity volume.Matrix
}

func (delay *stemDelay) align(stem *mixing.Data, samples, latency int) {
	if stem.Flush != nil {
		stem.Flush()
		stem.Flush = nil
	}

	input := stem.Data
	var gain volume.Matrix
	if len(input) != 0 && stem.Volume != 0 {
		gain = stem.PanMatrix.Apply(stem.Volume)
		if delay.unity.Channels != gain.Channels {
			delay.unity = volume.Matrix{Channels: gain.Channels}
			for side := range gain.Channels {
				delay.unity.Set(side, 1)
			}
		}
	} else if delay.pending == 0 {
		return
	}

	delay.resize(latency)
	if len(input) != samples || stem.Pos != 0 {
		stem.Data = make(mixing.MixBuffer, samples)
	}

	for frame := range stem.Data {
		var sample volume.StaticMatrix
		if offset := frame - stem.Pos; offset >= 0 && offset < len(input) && gain.Channels != 0 {
			sample = gain.ApplyToMatrix(input[offset]).StaticMatrix
		}

		stem.Data[frame] = volume.Matrix{Channels: delay.unity.Channels, StaticMatrix: delay.shift(sample)}
	}

	stem.Pos, stem.SamplesLen = 0, samples
	stem.PanMatrix, stem.Volume = delay.unity, 1
}

func (rack *echoSlots) alignStems(stems mixing.ChannelData, samples, latency int) mixing.ChannelData {
	if latency == 0 {
		rack.stemDelays = nil
		return stems
	}

	if extra := len(stems) - len(rack.stemDelays); extra > 0 {
		rack.stemDelays = append(rack.stemDelays, make([]stemDelay, extra)...)
	}

	for index := range rack.stemDelays {
		delay := &rack.stemDelays[index]
		if index >= len(stems) {
			if delay.pending == 0 {
				continue
			}

			stems = append(stems, make(mixing.ChannelData, index+1-len(stems))...)
		}

		delay.align(&stems[index], samples, latency)
	}

	return stems
}

func (rack *echoSlots) alignInputs(output *mixing.StereoMixer, samples, rate int) int {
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

	return latency
}
