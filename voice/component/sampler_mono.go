package component

import (
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/voice/loop"
	"github.com/gotracker/playback/voice/pcm"
)

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) SupportsMono() bool {
	return s.GetNumChannels() == 1 && s.BlockChannels() == 1
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) BlockChannels() int {
	channels := s.GetNumChannels()
	if _, ok := pcm.ViewInterleaved(s.settings.Sample, channels); !ok {
		return 0
	}

	if s.keyed.loopsEnabled {
		length := s.settings.Sample.Length()
		if !supportedLoop(s.settings.WholeLoop, length) || (s.keyOn && !supportedLoop(s.settings.SustainLoop, length)) {
			return 0
		}
	}

	return channels
}

func supportedLoop(candidate loop.Loop, length int) bool {
	var bounds loop.Settings
	switch current := candidate.(type) {
	case *loop.Disabled:
		return true
	case *loop.Normal:
		bounds = current.Settings
	case *loop.Legacy:
		bounds = current.Settings
	case *loop.PingPong:
		bounds = current.Settings
	default:
		return false
	}

	return bounds.Begin >= 0 && bounds.Begin < bounds.End && bounds.End <= length
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) RenderMono(dst []volume.Volume, pos sampling.Pos, step float32) sampling.Pos {
	return s.renderLanes(pos, sampling.NewIncrement(float64(step)), dst)
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) RenderStereo(left, right []volume.Volume, pos sampling.Pos, step float32) sampling.Pos {
	return s.renderLanes(pos, sampling.NewIncrement(float64(step)), left, right)
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) RenderQuad(dst [4][]volume.Volume, pos sampling.Pos, step float32) sampling.Pos {
	return s.renderLanes(pos, sampling.NewIncrement(float64(step)), dst[:]...)
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) RenderFixed(pos sampling.Pos, step sampling.Increment, dst [4][]volume.Volume) sampling.Pos {
	return s.renderLanes(pos, step, dst[:s.GetNumChannels()]...)
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) renderLanes(pos sampling.Pos, step sampling.Increment, lanes ...[]volume.Volume) sampling.Pos {
	mode := s.settings.Resampler.Mode()
	view, available := pcm.ViewInterleaved(s.settings.Sample, len(lanes))
	if !available || s.paula != nil || s.keyed.wrappedStart || s.settings.DownmixToMono {
		return s.renderScalar(lanes, pos, step)
	}

	active := s.activeLoop()
	length := s.settings.Sample.Length()
	unity := pos.WithIncrement(step).UseNearest()
	if mode >= sampling.SINC8LP {
		if unity || active != nil && !supportedLoop(active, length) {
			return s.renderScalar(lanes, pos, step)
		}

		return fillSinc(lanes, pos, step, &view, length, active, s.unkeyed.mixVol, s.settings.Resampler)
	}

	if unity || mode == sampling.Nearest {
		for idx := range lanes[0] {
			if active == nil && (pos.Pos < 0 || pos.Pos >= length) {
				for _, dst := range lanes {
					dst[idx] = 0
				}
			} else {
				delta := 0
				if unity {
					delta = int(pos.Phase() >> 31)
				}

				base := loop.Tap(active, pos.Pos, delta, length) * len(lanes)
				for channel, dst := range lanes {
					dst[idx] = s.unkeyed.mixVol.ApplySingle(view.At(base + channel))
				}
			}

			pos.Advance(step)
		}

		return pos
	}

	if !s.settings.CubicInterpolation {
		return fillLinear(lanes, pos, step, &view, length, active, s.unkeyed.mixVol, s.settings.IntegerLinear)
	}

	return fillCubic(lanes, pos, step, &view, length, active, s.unkeyed.mixVol)
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) renderScalar(lanes [][]volume.Volume, pos sampling.Pos, step sampling.Increment) sampling.Pos {
	for frame := range lanes[0] {
		sample := s.GetSample(pos.WithIncrement(step))
		for channel, dst := range lanes {
			dst[frame] = sample.Get(channel)
		}

		pos.Advance(step)
	}

	return pos
}

func canSlideSinc(active loop.Loop, frame int) bool {
	switch current := active.(type) {
	case nil, *loop.Legacy:
		return true
	case *loop.Normal:
		return frame < current.End-loop.LookaheadFrames || frame > current.End
	default:
		return false
	}
}

func fillSinc(lanes [][]volume.Volume, pos sampling.Pos, step sampling.Increment, src *pcm.InterleavedView,
	length int, active loop.Loop, gain volume.Volume, resampler *sampling.Resampler) sampling.Pos {
	_, pingPong := active.(*loop.PingPong)
	var windows [4]sampling.SincWindow
	previous := -1
	for idx := range lanes[0] {
		frame, phase := pos.Pos, pos.Phase()
		if pingPong || pos.IsReverse() {
			read := pos
			read.Pos, read.Frac = pos.InterpolationPosition()
			frame, phase = read.Pos, read.Phase()
		}

		if active == nil && (frame < 0 || frame >= length) {
			for _, dst := range lanes {
				dst[idx] = 0
			}

			previous = -1
			pos.Advance(step)
			continue
		}

		if previous >= 0 && frame == previous+1 && canSlideSinc(active, frame) {
			base := loop.Tap(active, frame, 4, length) * len(lanes)
			for channel := range lanes {
				windows[channel].Push(src.At(base + channel))
			}
		} else if previous < 0 || frame != previous {
			for tap := range 8 {
				base := loop.Tap(active, frame, tap-3, length) * len(lanes)
				for channel := range lanes {
					windows[channel].Set(tap, src.At(base+channel))
				}
			}
		}

		previous = frame
		for channel, dst := range lanes {
			dst[idx] = gain.ApplySingle(windows[channel].Filter(resampler, phase, step))
		}

		pos.Advance(step)
	}

	return pos
}

func fillCubic(lanes [][]volume.Volume, pos sampling.Pos, step sampling.Increment, src *pcm.InterleavedView,
	length int, active loop.Loop, gain volume.Volume) sampling.Pos {
	stride := len(lanes)
	_, pingPong := active.(*loop.PingPong)
	for idx := range lanes[0] {
		frame, frac := pos.Pos, pos.Frac
		if pingPong || pos.IsReverse() {
			frame, frac = pos.InterpolationPosition()
		}

		if active == nil && (frame < 0 || frame >= length) {
			for _, dst := range lanes {
				dst[idx] = 0
			}

			pos.Advance(step)
			continue
		}

		start := loop.Tap(active, frame, 0, length) * stride
		if frac > 0 {
			prev := loop.Tap(active, frame, -1, length) * stride
			end := loop.Tap(active, frame, 1, length) * stride
			next := loop.Tap(active, frame, 2, length) * stride
			for channel, dst := range lanes {
				value := catmullRom(src.At(prev+channel), src.At(start+channel), src.At(end+channel), src.At(next+channel), frac)
				dst[idx] = gain.ApplySingle(value)
			}
		} else {
			for channel, dst := range lanes {
				dst[idx] = gain.ApplySingle(src.At(start + channel))
			}
		}

		pos.Advance(step)
	}

	return pos
}

func fillLinear(lanes [][]volume.Volume, pos sampling.Pos, step sampling.Increment, src *pcm.InterleavedView,
	length int, active loop.Loop, gain volume.Volume, integer bool) sampling.Pos {
	end := length
	first := pos.Pos
	switch current := active.(type) {
	case *loop.Normal:
		end = current.End
		if first >= end {
			first, _ = current.CalcPos(first, length)
		}

	case *loop.PingPong:
		end = current.End
	}

	stride := len(lanes)
	if stride <= 2 && first >= 0 && first < end-1 {
		next, ok := pos.ForwardSpan(step, len(lanes[0]))
		if ok && next.Pos-pos.Pos < end-1-first {
			if integer {
				for channel, dst := range lanes {
					phase := uint64(pos.Phase())
					for index := range dst {
						offset := (first+int(phase>>32))*stride + channel
						dst[index] = gain.ApplySingle(integerLinear(src.At(offset), src.At(offset+stride), uint32(phase)))
						phase += uint64(step)
					}
				}

				return next
			}

			fillSpan(lanes, pos, step, src, first, gain)
			return next
		}
	}

	for idx := range lanes[0] {
		frame := pos.Pos
		next := frame + 1
		if frame < 0 || frame >= end-1 {
			switch {
			case active != nil:
				if pos.Frac > 0 {
					next = loop.Tap(active, frame, 1, length)
				}

				frame = loop.Tap(active, frame, 0, length)
			case length > 0 && frame == length-1:
				next = frame
			default:
				for _, dst := range lanes {
					dst[idx] = 0
				}

				pos.Advance(step)
				continue
			}
		}

		for channel, dst := range lanes {
			value := src.At(frame*stride + channel)
			if pos.Frac > 0 && next != frame {
				other := src.At(next*stride + channel)
				if integer {
					value = integerLinear(value, other, pos.Phase())
				} else {
					value += volume.Volume(pos.Frac) * (other - value)
				}
			}

			dst[idx] = gain.ApplySingle(value)
		}

		pos.Advance(step)
	}

	return pos
}

func fillSpan(lanes [][]volume.Volume, pos sampling.Pos, step sampling.Increment, src *pcm.InterleavedView,
	first int, gain volume.Volume) {
	phase := uint64(pos.Phase())
	left := lanes[0]
	if len(lanes) == 1 {
		for index := range left {
			frame := first + int(phase>>32)
			value := src.At(frame)
			if pos.Frac > 0 {
				value += volume.Volume(pos.Frac) * (src.At(frame+1) - value)
			}

			left[index] = gain.ApplySingle(value)
			phase += uint64(step)
			pos.SetPhase(uint32(phase))
		}

		return
	}

	right := lanes[1]
	for index := range left {
		leftValue, rightValue := src.LinearStereo(first+int(phase>>32), volume.Volume(pos.Frac))
		left[index] = gain.ApplySingle(leftValue)
		right[index] = gain.ApplySingle(rightValue)
		phase += uint64(step)
		pos.SetPhase(uint32(phase))
	}
}
