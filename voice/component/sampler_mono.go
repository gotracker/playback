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
	if mode := s.settings.Resampler.Mode(); s.paula != nil || mode == sampling.Nearest || mode >= sampling.SINC8LP {
		for frame := range lanes[0] {
			sample := s.GetSample(pos.WithIncrement(step))
			for channel, dst := range lanes {
				dst[frame] = sample.Get(channel)
			}

			pos.Advance(step)
		}

		return pos
	}

	view, _ := pcm.ViewInterleaved(s.settings.Sample, len(lanes))
	active := s.activeLoop()

	length := s.settings.Sample.Length()
	next := pos
	for channel, dst := range lanes {
		if s.settings.CubicInterpolation {
			next = fillCubicLane(dst, pos, step, &view, length, active, s.unkeyed.mixVol, channel, len(lanes))
		} else {
			next = fillLane(dst, pos, step, &view, length, active, s.unkeyed.mixVol, channel, len(lanes))
		}
	}

	return next
}

func fillCubicLane(dst []volume.Volume, pos sampling.Pos, step sampling.Increment, src *pcm.InterleavedView,
	length int, active loop.Loop, gain volume.Volume, channel, stride int) sampling.Pos {
	_, pingPong := active.(*loop.PingPong)
	for idx := range dst {
		frame, frac := pos.Pos, pos.Frac
		if pingPong {
			frame, frac = pos.InterpolationPosition()
		}

		if active == nil && (frame < 0 || frame >= length) {
			dst[idx] = 0
			pos.Advance(step)
			continue
		}

		at := func(delta int) volume.Volume {
			return src.At(loop.Tap(active, frame, delta, length)*stride + channel)
		}

		value := at(0)
		if frac > 0 {
			value = catmullRom(at(-1), value, at(1), at(2), frac)
		}

		dst[idx] = gain.ApplySingle(value)
		pos.Advance(step)
	}

	return pos
}

func fillLane(dst []volume.Volume, pos sampling.Pos, step sampling.Increment, src *pcm.InterleavedView,
	length int, active loop.Loop, gain volume.Volume, channel, stride int) sampling.Pos {
	end := length
	switch current := active.(type) {
	case *loop.Normal:
		end = current.End
	case *loop.PingPong:
		end = current.End
	}

	last := (length-1)*stride + channel
	for idx := range dst {
		frame := pos.Pos
		var value volume.Volume
		switch {
		case end > 0 && uint(frame) < uint(end-1):
			base := frame*stride + channel
			value = src.At(base)
			if pos.Frac > 0 {
				value += volume.Volume(pos.Frac) * (src.At(base+stride) - value)
			}

		case active != nil:
			mapped := loop.Tap(active, frame, 0, length)
			value = src.At(mapped*stride + channel)
			if pos.Frac > 0 {
				next := loop.Tap(active, frame, 1, length)
				value += volume.Volume(pos.Frac) * (src.At(next*stride+channel) - value)
			}

		case length > 0 && frame == length-1:
			value = src.At(last)
		}

		dst[idx] = gain.ApplySingle(value)
		pos.Advance(step)
	}

	return pos
}
