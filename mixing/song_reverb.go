package mixing

import (
	"math"
	"runtime"

	"github.com/gotracker/playback/mixing/volume"
)

type plateFrame [2]int32

type SongReverb struct {
	sse2                                        bool
	rate, remaining, cursor                     int
	lowpass, damping, decay                     int32
	dry, early, direct, cross                   int32
	lateDelay                                   int
	taps                                        [7]int
	input, history, diffusion, damped, last, dc plateFrame
	reflections                                 [8192]plateFrame
	late                                        [4096]plateFrame
	lines                                       [4][2048]plateFrame
}

var plateTaps = [...]struct {
	percent     int
	left, right plateFrame
}{
	{0, plateFrame{9830, 0}, plateFrame{0, 6554}},
	{10, plateFrame{6554, 0}, plateFrame{0, 13107}},
	{24, plateFrame{-9830, 0}, plateFrame{0, 13107}},
	{36, plateFrame{13107, 0}, plateFrame{0, -6554}},
	{54, plateFrame{16384, -1638}, plateFrame{-1638, 16384}},
	{61, plateFrame{-13107, -328}, plateFrame{-328, 8192}},
	{73, plateFrame{-11468, 3277}, plateFrame{-3277, -11468}},
}

func plateLowpass(rate int, gain float64) int32 {
	gain *= gain
	cosine := math.Cos(2 * math.Pi * 5000 / float64(rate))
	root := math.Sqrt(2*gain*(1-cosine) - gain*gain*(1-cosine*cosine))
	return int32(math.Round(32768 * (1 - root - gain*cosine) / (1 - gain)))
}

func NewSongReverb(rate int, depth uint8) *SongReverb {
	if depth == 0 {
		depth = 8
	}

	depth = min(depth, 16)
	room := &SongReverb{
		rate: rate,
		sse2: runtime.GOARCH == "amd64" || runtime.GOARCH == "386",
	}

	level := int32(depth) * 2048
	room.dry = min(16, (36-int32(depth))/2)
	room.early = min(level, 32767) / 8
	room.direct, room.cross = (level+127)/8, (level+255)/16
	reflections := int(0.002 * float32(rate))
	first := min(max(reflections, 96), 7500)
	late := int(0.010*float32(rate)) + reflections - first
	room.lateDelay = min(max(late, 128), 3800)
	for idx, tap := range plateTaps {
		room.taps[idx] = first + (tap.percent*room.lateDelay+50)/100
	}

	const path = 149 + 223 + 421 + 647 + 683 + 811 + 773 + 1013
	decay := float32(int(1.30*float32(rate)) + late - room.lateDelay)
	feedback := func(frames float32) float32 {
		return float32(math.Pow(float64(float32(0.001)), float64(path/max(path, frames))))
	}

	room.decay = min(int32(32768*feedback(decay)), 0x7ff0)
	room.lowpass = plateLowpass(rate, math.Pow(10, -0.1))
	damping := feedback(0.9 * decay)
	room.damping = min(max(plateLowpass(rate, float64(damping*damping)), 256), 0x7f00)
	return room
}

func (room *SongReverb) PendingFrames() int { return room.remaining }

func plateClamp(value int32) int32 { return min(max(value, -32768), 32767) }

func (room *SongReverb) scale(value int32, bits uint) int32 {
	if room.sse2 {
		return value >> bits
	}

	return value / (1 << bits)
}

func (room *SongReverb) diffuse(input, delayed, coefficient int32) (int32, int32) {
	stored := plateClamp(input - room.scale(delayed*coefficient, 16))
	return stored, plateClamp(delayed + room.scale(stored*coefficient, 16))
}

func (room *SongReverb) reflect(input plateFrame) plateFrame {
	pos := room.cursor
	for side, sample := range input {
		value := sample >> 12
		room.input[side] = value + ((value - room.input[side]) * room.lowpass >> 15)
		value = plateClamp(room.input[side])
		lp := room.scale(plateClamp(room.history[side]-value)*room.lowpass, 16)
		room.history[side] = plateClamp(value + plateClamp(2*lp))
		room.diffusion[side], room.reflections[pos&8191][side] = room.diffuse(room.history[side], room.diffusion[side], 28280)
	}

	var sum, first plateFrame
	for idx, tap := range plateTaps {
		pair := room.reflections[(pos-room.taps[idx])&8191]
		for side := range pair {
			sum[0] += tap.left[side] * pair[side]
			sum[1] += tap.right[side] * pair[side]
		}

		if idx == 3 {
			first = plateFrame{plateClamp(room.scale(sum[0], 15)), plateClamp(room.scale(sum[1], 15))}
			sum = plateFrame{}
		}
	}

	for side := range sum {
		second := room.scale(sum[side], 15)
		if room.sse2 {
			second = plateClamp(second)
		}

		sum[side] = plateClamp(first[side] + second)
	}

	return sum
}

func (room *SongReverb) decayFrame(input plateFrame) plateFrame {
	const diffusion = 16711
	pos := room.cursor & 2047
	var immediate, blend, tapOnly plateFrame
	var taps [2]plateFrame
	for side := range input {
		feedback := room.lines[3][(pos-1546-480*side)&2047][side]
		lp := room.scale(plateClamp(room.damped[side]-feedback)*room.damping, 16)
		room.damped[side] = plateClamp(feedback + plateClamp(2*lp))
		source := plateClamp(room.scale(room.decay*room.damped[side], 15) + room.scale(input[side], 2))
		delayed := room.lines[0][(pos-298-148*side)&2047][side]
		room.lines[0][pos][side], room.lines[1][pos][side] = room.diffuse(source, delayed, diffusion)
		immediate[side] = plateClamp(source + room.lines[1][pos][side])
		taps[side] = room.lines[1][(pos-1366-256*side)&2047]
		blend[side] = room.scale(7*taps[side][side]+taps[side][1-side], 3)
		delayed = room.lines[2][(pos-842-452*side)&2047][side]
		room.lines[2][pos][side], room.lines[3][pos][side] = room.diffuse(blend[side], delayed, diffusion)
		if room.sse2 {
			tapOnly[side] = blend[side] * diffusion >> 16
		} else {
			tapOnly[side] = room.lines[2][pos][side] * diffusion / 65536
		}
	}

	var result plateFrame
	for side, tap := range taps {
		for lane := range tap {
			gain := room.cross
			if side == lane {
				gain = room.direct
			}

			last := room.lines[3][pos][lane]
			if side == 1 {
				last = tapOnly[lane]
			}

			mixed := plateClamp(plateClamp(immediate[lane]+tap[lane]) - blend[lane])
			result[side] += gain * plateClamp(mixed+last)
		}
	}

	return result
}

func (room *SongReverb) Process(frame StereoFrame) StereoFrame {
	return room.process(frame, frame != (StereoFrame{}))
}

func (room *SongReverb) ProcessSend(frames []StereoFrame, active bool) {
	for idx, frame := range frames {
		frames[idx] = room.process(frame, active)
	}
}

func (room *SongReverb) process(frame StereoFrame, active bool) StereoFrame {
	if active {
		room.remaining = room.rate * 5
	} else if room.remaining == 0 {
		return StereoFrame{}
	} else {
		room.remaining--
	}

	const scale = 1 << 27
	var input plateFrame
	for side, value := range frame {
		input[side] = int32(min(max(float64(value)*scale, math.MinInt32), math.MaxInt32))
	}

	early := room.reflect(input)
	room.late[room.cursor&4095] = early
	late := room.decayFrame(room.late[(room.cursor-room.lateDelay)&4095])
	room.cursor++
	for side := range frame {
		wet := early[side]*room.early + late[side]
		difference := room.last[side] - wet
		room.last[side] = wet
		room.dc[side] += room.scale(difference, 10) - difference
		frame[side] = volume.Volume((input[side]>>4)*room.dry+room.dc[side]) / scale
		room.dc[side] -= room.scale(room.dc[side], 9)
	}

	if room.remaining == 0 {
		clear(room.lines[:])
		clear(room.late[:])
		clear(room.reflections[:])
		room.input, room.history, room.diffusion, room.damped, room.last, room.dc = plateFrame{}, plateFrame{}, plateFrame{}, plateFrame{}, plateFrame{}, plateFrame{}
	}

	return frame
}
