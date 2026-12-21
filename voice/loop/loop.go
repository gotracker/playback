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

const lookaheadFrames = 16

func (settings Settings) needsPadding(center, delta int) bool {
	return center+delta >= settings.End || center >= max(settings.Begin, settings.End-lookaheadFrames)
}

func Tap(active Loop, frame, delta, length int) int {
	if active == nil {
		return min(max(0, frame+delta), length-1)
	}

	if bounce, ok := active.(*PingPong); ok && bounce.End > bounce.Begin {
		center, _ := bounce.CalcPos(frame, length)
		if frame >= bounce.End {
			next, _ := bounce.CalcPos(frame+1, length)
			if next < center || next == center && center == bounce.Begin {
				delta = -delta
			}
		}

		if !bounce.needsPadding(center, delta) {
			return min(max(0, center+delta), length-1)
		}

		cycle := 2 * bounce.Length()
		if bounce.IT {
			cycle--
		}

		phase := (center - bounce.Begin + delta) % cycle
		if phase < 0 {
			phase += cycle
		}

		return bounce.Begin + min(phase, cycle-1-phase)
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
