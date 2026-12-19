package component

import (
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/voice/loop"
	"github.com/gotracker/playback/voice/pcm"
)

func (s *Sampler[TPeriod, TMixingVolume, TVolume]) SupportsMono() bool {
	if _, ok := pcm.ViewMono(s.settings.Sample); !ok {
		return false
	}

	if !s.keyed.loopsEnabled {
		return true
	}

	length := s.settings.Sample.Length()
	return supportedLoop(s.settings.WholeLoop, length) &&
		(!s.keyOn || supportedLoop(s.settings.SustainLoop, length))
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
	view, _ := pcm.ViewMono(s.settings.Sample)
	var active loop.Loop
	if s.canLoop() {
		active = s.settings.WholeLoop
		if s.keyOn && s.settings.SustainLoop.Enabled() {
			active = s.settings.SustainLoop
		}
	}

	return fillMono(dst, pos, step, &view, s.settings.Sample.Length(), active, s.unkeyed.mixVol)
}

func fillMono(dst []volume.Volume, pos sampling.Pos, step float32, src *pcm.MonoView,
	length int, active loop.Loop, gain volume.Volume) sampling.Pos {
	end := length
	switch current := active.(type) {
	case *loop.Normal:
		end = current.End
	case *loop.PingPong:
		end = current.End
	}

	for idx := range dst {
		frame := pos.Pos
		var value volume.Volume
		switch {
		case uint(frame) < uint(end-1):
			value = src.At(frame)
			if pos.Frac > 0 {
				value += volume.Volume(pos.Frac) * (src.At(frame+1) - value)
			}
		case active != nil:
			mapped, _ := active.CalcPos(frame, length)
			value = src.At(mapped)
			if pos.Frac > 0 {
				next, _ := active.CalcPos(frame+1, length)
				value += volume.Volume(pos.Frac) * (src.At(next) - value)
			}
		case frame >= length-1:
			value = monoTail(src, frame-length, length)
			if pos.Frac > 0 {
				value += volume.Volume(pos.Frac) * (monoTail(src, frame-length+1, length) - value)
			}
		}

		dst[idx] = gain.ApplySingle(value)
		pos.Add(step)
	}

	return pos
}

func monoTail(src *pcm.MonoView, offset, length int) volume.Volume {
	last := src.At(length - 1)
	if offset >= 32 {
		return last.ApplySingle(0)
	}

	if offset < 0 {
		return last
	}

	return last.ApplySingle(1 / volume.Volume(int(1<<offset)))
}
