package plugin

import (
	"math"
	"testing"

	"github.com/gotracker/playback/mixing"
)

func reverbEnergy(frames []mixing.StereoFrame) float64 {
	var energy float64
	for _, pair := range frames {
		energy += float64(pair[0]*pair[0] + pair[1]*pair[1])
	}

	return energy
}

func TestI3DL2Reverb(t *testing.T) {
	input := make([]mixing.StereoFrame, 24001)
	input[0] = mixing.StereoFrame{1, -0.5}
	levels := make(map[float64]bool)
	for quality := range 4 {
		saved := savedDMO(0xef985e71, 0.95, 1, 0, 0.1, 0.5, 1, 0, 0.9, 0.1, 1, 1, 0.25, float32(quality)/3)
		got := splitCheck(t, saved, input, 24000)
		first := 0.68 * 0.761
		if quality&1 != 0 {
			first *= 0.618034
		}

		if quality&2 == 0 {
			first /= 2
		}

		tail := reverbEnergy(got[12000:])
		if math.Abs(float64(got[0][0])-first) > 1e-6 || got[0][1] != 0 || !(tail > 0 && tail < reverbEnergy(got[:12000])) || levels[tail] {
			t.Fatalf("quality %d first %v tail %v",
				quality,
				got[0],
				tail)
		}

		levels[tail] = true
		processor := NewBuiltin(saved)
		processor.Process(input[:301], got[:301], Context{Rate: 24000})
		processor.SetParameter(12, float32(quality^1)/3)
		processor.Process(input[301:4000], got[301:4000], Context{Rate: 24000})
		if reverbEnergy(got[301:4000]) == 0 {
			t.Fatal("line count reset tail")
		}

		processor.SetParameter(12, float32(quality^2)/3)
		processor.Process(input[4000:], got[4000:], Context{Rate: 24000})
		if reverbEnergy(got[4000:]) != 0 {
			t.Fatal("rate change retained tail")
		}
	}
}

func TestWavesReverb(t *testing.T) {
	for rate, first := range map[int]int{24000: 779, 48000: 1558} {
		input := make([]mixing.StereoFrame, rate)
		input[0][0] = 1
		wet := splitCheck(t, savedDMO(0x87fc0268, 1, 1, 0.3, 0.7), input, rate)
		if reverbEnergy(wet[:first]) > 1e-20 || wet[first][1] >= -0.1 || math.Abs(float64(wet[first][0])) > 1e-10 {
			t.Fatalf("rate %d first return %d: %v",
				rate,
				first,
				wet[first])
		}

		late := reverbEnergy(wet[rate/2:])
		if late <= 0 || late >= reverbEnergy(wet[:rate/2]) {
			t.Fatalf("rate %d tail %v",
				rate,
				late)
		}

		short := splitCheck(t, savedDMO(0x87fc0268, 1, 1, 0.1, 0.7), input, rate)
		damped := splitCheck(t, savedDMO(0x87fc0268, 1, 1, 0.3, 0), input, rate)
		if reverbEnergy(short[rate/2:]) >= late || reverbEnergy(damped[rate/2:]) >= late {
			t.Fatal("time or HF ratio did not shorten tail")
		}

		quiet := splitCheck(t, savedDMO(0x87fc0268, 0.875, 0, 0.3, 1), input, rate)
		if math.Abs(float64(quiet[0][0])-math.Pow(10, -0.6)) > 1e-6 {
			t.Fatal("dry input gain")
		}
	}
}
