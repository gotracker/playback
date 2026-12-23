package loop

// Loop is a loop interface
type Loop interface {
	Enabled() bool
	Length() int
	CalcPos(pos int, length int) (int, bool)
}

// Settings is details about a loop
type Settings struct {
	Begin int
	End   int
}

const LookaheadFrames = 16

func (settings Settings) needsPadding(center, delta int) bool {
	return center+delta >= settings.End || center >= max(settings.Begin, settings.End-LookaheadFrames)
}

func Tap(active Loop, frame, delta, length int) int {
	if active == nil {
		return min(max(0, frame+delta), length-1)
	}

	if bounce, ok := active.(*PingPong); ok && bounce.End > bounce.Begin {
		if frame >= bounce.End {
			return bounce.reflect(frame+delta, true)
		}

		center := max(0, frame)
		if !bounce.needsPadding(center, delta) {
			return min(max(0, center+delta), length-1)
		}

		return bounce.reflect(center+delta, false)
	}

	if normal, ok := active.(*Normal); ok && normal.End > normal.Begin {
		center, wrapped := normal.CalcPos(frame, length)
		if wrapped || normal.needsPadding(center, delta) {
			span := normal.End - normal.Begin
			relative := (center - normal.Begin + delta) % span
			if relative < 0 {
				relative += span
			}

			return normal.Begin + relative
		}

		return min(max(0, center+delta), length-1)
	}

	pos, _ := active.CalcPos(frame+delta, length)
	return pos
}

// CalcLoopPos returns the new location and looped flag within a pair of loops (normal and sustain)
func CalcLoopPos(loop Loop, sustain Loop, pos int, length int, keyOn bool) (int, bool) {
	if loop == nil {
		loop = &Disabled{}
	}
	if sustain == nil {
		sustain = &Disabled{}
	}

	if keyOn && sustain.Enabled() {
		// sustain loop
		return sustain.CalcPos(pos, length)
	}
	// non-sustain loop
	return loop.CalcPos(pos, length)
}
