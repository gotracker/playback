package mixing

import (
	"math"
	"slices"

	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
)

type ST3Mixer struct {
	ST3Clock
	divisor      int
	dacClock     int64
	mono         bool
	paula        *paulaOutput
	card         *CardDAC
	cardGain     volume.Volume
	gus          bool
	interleaved  bool
	pendingByte  bool
	secondByte   volume.Volume
	phase, scale int64
	sums         [][2]int
	post         [2048]volume.Volume
	history      [8]volume.Matrix
	output       *sampling.Resampler
	frames       []StereoFrame
}

func NewST3Mixer(master uint8, proStereo bool) *ST3Mixer {
	mix := newST3Mixer(master)
	mix.dacClock, mix.divisor = 1000000, 23
	mix.output = sampling.NewResampler(sampling.SINC8LP)
	if mix.mono {
		mix.clock = 43478
	} else if proStereo {
		mix.divisor = 46
	} else {
		mix.interleaved = true
	}

	return mix
}

func NewST3CardMixer(master uint8, card *CardDAC, gus bool) *ST3Mixer {
	mix := &ST3Mixer{
		card:     card,
		gus:      gus,
		ST3Clock: NewST3Clock(card),
		dacClock: int64(card.clock),
		divisor:  card.divisor,
		mono:     card.mono || master&128 == 0,
		output:   card.output,
	}

	level := max(16, int(master&127))
	if gus {
		level = 48
	} else if !mix.mono {
		level = min(127, level*11/8-2)
	}

	mix.cardGain = volume.Volume(level) / (128 * 32768)
	return mix
}

func newST3Mixer(master uint8) *ST3Mixer {
	mix := &ST3Mixer{ST3Clock: NewST3Clock(nil), mono: master&128 == 0}
	level := int(master & 127)
	if !mix.mono {
		level = min(127, level*11/8-2)
	}

	span := 32768 / max(16, level)
	start := (len(mix.post) - span) / 2
	for idx := range mix.post {
		value := min(255, max(0, (idx-start)*256/span)) - 128
		mix.post[idx] = volume.Volume(value) / 128
	}

	return mix
}

func (mix *ST3Mixer) Begin(rate, frames int) {
	scale := int64(rate) * int64(mix.divisor)
	if mix.paula != nil {
		mix.paula.settings.Rate = rate
	}

	if mix.scale != 0 && scale != mix.scale {
		mix.phase = mix.phase * scale / mix.scale
	}

	mix.scale = scale
	count := int((mix.phase + int64(frames)*mix.dacClock) / scale)
	if mix.interleaved {
		if !mix.pendingByte {
			count++
		}

		count /= 2
	}

	mix.sums = slices.Grow(mix.sums[:0], count)[:count]
	clear(mix.sums)
}

func (mix *ST3Mixer) BeginSend(send *ST3Mixer) *ST3Mixer {
	if send == nil {
		send = &ST3Mixer{
			ST3Clock:    mix.ST3Clock,
			divisor:     mix.divisor,
			dacClock:    mix.dacClock,
			mono:        mix.mono,
			card:        mix.card,
			cardGain:    mix.cardGain,
			gus:         mix.gus,
			interleaved: mix.interleaved,
			post:        mix.post,
			output:      mix.output,
		}

		if mix.paula != nil {
			send.paula = &paulaOutput{}
		}
	}

	if mix.paula != nil {
		send.paula.settings = mix.paula.settings
	}

	send.phase, send.scale, send.pendingByte = mix.phase, mix.scale, mix.pendingByte
	send.sums = slices.Grow(send.sums[:0], len(mix.sums))[:len(mix.sums)]
	clear(send.sums)
	return send
}

func (mix *ST3Mixer) Add(source sampling.SampleStream, pos sampling.Pos, hz, level, pan int, nearest bool) sampling.Pos {
	step := sampling.Increment((int64(hz) << 16) / int64(mix.clock) << 16)
	if mix.gus {
		step = sampling.Increment((int64(hz) << 9) * int64(mix.divisor) / mix.dacClock << 23)
	}

	if step <= 0 {
		return pos
	}

	weight := min(max(level, 0), 63) * 255 / 63
	if weight == 0 {
		pos.Advance(step * sampling.Increment(len(mix.sums)))
		return pos
	}

	left, right := mix.mono || pan <= 8, mix.mono || pan >= 8
	if mix.card != nil {
		gain := min(63, max(0, level)) * 32768 / 63
		leftGain, rightGain := gain, gain
		if mix.gus && !mix.mono {
			balance := float64(min(15, max(0, pan))) / 15
			leftGain = int(math.Round(float64(gain) * math.Sqrt(1-balance)))
			rightGain = int(math.Round(float64(gain) * math.Sqrt(balance)))
		} else if !left {
			leftGain = 0
		} else if !right {
			rightGain = 0
		}

		return mix.addCardVoice(source, pos, step, leftGain, rightGain, nearest)
	}

	pos = pos.WithIncrement(step)
	for idx := range mix.sums {
		read := pos
		if nearest {
			read.SetPhase(0)
		}

		sample := source.GetSample(read).AsMono()
		value := min(32767, max(-32768, int(sample.StaticMatrix[0]*32768))) >> 8
		value = value * weight >> 8
		if left {
			mix.sums[idx][0] += value
		}

		if right {
			mix.sums[idx][1] += value
		}

		pos.Advance(step)
	}

	return pos
}

func (mix *ST3Mixer) addCardVoice(source sampling.SampleStream, pos sampling.Pos, step sampling.Increment, leftGain, rightGain int, nearest bool) sampling.Pos {
	pos = pos.WithIncrement(step)
	for idx := range mix.sums {
		read := pos
		if nearest {
			read.SetPhase(0)
		}

		sample := source.GetSample(read).AsMono()
		value := min(32767, max(-32768, int(sample.StaticMatrix[0]*32768)))
		mix.sums[idx][0] += value * leftGain >> 15
		mix.sums[idx][1] += value * rightGain >> 15
		pos.Advance(step)
	}

	return pos
}

func (mix *ST3Mixer) OutputBuffer(count int) []StereoFrame {
	mix.frames = slices.Grow(mix.frames[:0], count)[:count]
	return mix.frames
}

func (mix *ST3Mixer) Render(frames []StereoFrame) {
	next := 0
	pos := sampling.Pos{}.WithIncrement(sampling.Increment((mix.dacClock << 32) / mix.scale))
	if mix.paula != nil {
		mix.paula.render(mix, pos, frames)
		return
	}

	for idx := range frames {
		mix.phase += mix.dacClock
		for mix.phase >= mix.scale {
			mix.phase -= mix.scale
			var left, right volume.Volume
			if mix.pendingByte {
				left, right = mix.secondByte, mix.secondByte
				mix.pendingByte = false
			} else {
				pair := mix.sums[next]
				next++
				if mix.card != nil {
					out := mix.card.quantize(StereoFrame{volume.Volume(pair[0]) * mix.cardGain, volume.Volume(pair[1]) * mix.cardGain})
					left, right = out[0], out[1]
				} else {
					left, right = mix.post[(1024+pair[0])&2047], mix.post[(1024+pair[1])&2047]
				}

				if mix.interleaved {
					mix.secondByte, mix.pendingByte = left, true
					left = right
				}
			}

			copy(mix.history[:], mix.history[1:])
			mix.history[7] = volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{left, right}}
		}

		pos.SetPhase(uint32((mix.phase << 32) / mix.scale))
		out := mix.output.Filter(pos, &mix.history)
		frames[idx] = StereoFrame{out.StaticMatrix[0], out.StaticMatrix[1]}
	}
}
