package envelope

import (
	"math"

	"github.com/gotracker/playback/voice/loop"
)

// Envelope is an envelope for instruments
type Envelope[T any] struct {
	Enabled bool
	Carry   bool
	Loop    loop.Loop
	Sustain loop.Loop
	Length  int
	Values  []Point[T]
}

func (env *Envelope[T]) NormalizeTicks(repairHighByte bool) {
	env.Length = 0
	if len(env.Values) == 0 {
		env.Enabled = false
		return
	}

	env.Values[0].Pos = 0
	for idx := 1; idx < len(env.Values); idx++ {
		prev, current := &env.Values[idx-1], &env.Values[idx]
		if repairHighByte && current.Pos < prev.Pos && current.Pos < 256 {
			current.Pos |= prev.Pos & 0xff00
			if current.Pos < prev.Pos {
				current.Pos = min(current.Pos+256, 65535)
			}
		}

		current.Pos = max(prev.Pos, current.Pos)
		prev.Length = current.Pos - prev.Pos
	}

	last := &env.Values[len(env.Values)-1]
	last.Length = math.MaxInt
	env.Length = last.Pos
}

func (env Envelope[T]) NodeLoop(enabled bool, first, last uint8, inclusive bool) loop.Loop {
	if !enabled || first > last || int(last) >= len(env.Values) {
		return &loop.Disabled{}
	}

	begin, end := env.Values[first].Pos, env.Values[last].Pos
	if begin > end {
		return &loop.Disabled{}
	}

	if inclusive {
		end++
	}

	return &loop.Normal{Settings: loop.Settings{Begin: begin, End: end}}
}
