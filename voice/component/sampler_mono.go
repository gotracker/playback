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
	return s.renderLanes(pos, step, dst)
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) RenderStereo(left, right []volume.Volume, pos sampling.Pos, step float32) sampling.Pos {
	return s.renderLanes(pos, step, left, right)
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) RenderQuad(dst [4][]volume.Volume, pos sampling.Pos, step float32) sampling.Pos {
	return s.renderLanes(pos, step, dst[:]...)
}

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) renderLanes(pos sampling.Pos, step float32, lanes ...[]volume.Volume) sampling.Pos {
	view, _ := pcm.ViewInterleaved(s.settings.Sample, len(lanes))
	var active loop.Loop
	if s.canLoop() {
		active = s.settings.WholeLoop
		if s.keyOn && s.settings.SustainLoop.Enabled() {
			active = s.settings.SustainLoop
		}
	}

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

func fillCubicLane(dst []volume.Volume, pos sampling.Pos, step float32, src *pcm.InterleavedView,
	length int, active loop.Loop, gain volume.Volume, channel, stride int) sampling.Pos {
	at := func(frame int) volume.Volume {
		if active != nil {
			frame, _ = active.CalcPos(frame, length)
		} else if frame >= length {
			return laneTail(src, frame-length, (length-1)*stride+channel)
		}
		return src.At(frame*stride + channel)
	}
	for idx := range dst {
		frame := pos.Pos
		if frame < 0 && active == nil {
			dst[idx] = 0
			pos.Add(step)
			continue
		}
		value := at(frame)
		if pos.Frac > 0 {
			value = catmullRom(at(max(0, frame-1)), value, at(frame+1), at(frame+2), pos.Frac)
		}
		dst[idx] = gain.ApplySingle(value)
		pos.Add(step)
	}
	return pos
}

func fillLane(dst []volume.Volume, pos sampling.Pos, step float32, src *pcm.InterleavedView,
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
		case uint(frame) < uint(end-1):
			base := frame*stride + channel
			value = src.At(base)
			if pos.Frac > 0 {
				value += volume.Volume(pos.Frac) * (src.At(base+stride) - value)
			}
		case active != nil:
			mapped, _ := active.CalcPos(frame, length)
			value = src.At(mapped*stride + channel)
			if pos.Frac > 0 {
				next, _ := active.CalcPos(frame+1, length)
				value += volume.Volume(pos.Frac) * (src.At(next*stride+channel) - value)
			}
		case frame >= length-1:
			value = laneTail(src, frame-length, last)
			if pos.Frac > 0 {
				value += volume.Volume(pos.Frac) * (laneTail(src, frame-length+1, last) - value)
			}
		}

		dst[idx] = gain.ApplySingle(value)
		pos.Add(step)
	}

	return pos
}

func laneTail(src *pcm.InterleavedView, offset, lastIndex int) volume.Volume {
	last := src.At(lastIndex)
	if offset >= 32 {
		return last.ApplySingle(0)
	}

	if offset < 0 {
		return last
	}

	return last.ApplySingle(1 / volume.Volume(int(1<<offset)))
}
