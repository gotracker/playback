package mixing

import (
	"slices"
	"testing"

	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
)

type st3Ramp struct{}

func (st3Ramp) GetSample(pos sampling.Pos) volume.Matrix {
	return volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{volume.Volume(32*pos.Pos-64) / 128}}
}

func TestST3PCMMix(t *testing.T) {
	mix := NewST3Mixer(128+25, true)
	mix.Begin(48000, 14)
	pos := mix.Add(st3Ramp{}, sampling.Pos{}, 11000, 64, 0, true)
	if pos.Pos != 3 || pos.Phase() != 0 || !slices.Equal(mix.sums, [][2]int{{-64, 0}, {-64, 0}, {-32, 0}, {-32, 0}, {}, {}}) {
		t.Fatalf("half-rate left channel: %v at %+v",
			mix.sums,
			pos)
	}

	mix.Add(st3Ramp{}, sampling.Pos{}, 22000, 32, 15, true)
	if mix.sums[0] != [2]int{-64, -33} || mix.sums[5] != [2]int{0, 48} {
		t.Fatalf("right-channel volume table: %v",
			mix.sums)
	}

	if mix.post[0] != -1 || mix.post[1024] != 0 || mix.post[1024+64] != 0.125 || mix.post[2047] != 127.0/128 {
		t.Fatal("incorrect 8-bit postmix table")
	}

	mono := NewST3Mixer(32, false)
	mono.Begin(48000, 8)
	mono.Add(st3Ramp{}, sampling.Pos{}, 43478, 63, 15, true)
	if len(mono.sums) != 7 || mono.sums[0] != [2]int{-64, -64} {
		t.Fatal("expected mono at the faster DSP clock")
	}
}

func TestST3StereoSampleFold(t *testing.T) {
	for _, mix := range []*ST3Mixer{
		NewST3Mixer(0xa0, true),
		NewST3CardMixer(0xa0, NewCardDAC(44100, 1, 16, false), true),
	} {
		sum := func(channels int, left, right volume.Volume) [2]int {
			stream := testStream{value: volume.Matrix{Channels: channels, StaticMatrix: volume.StaticMatrix{left, right}}}
			mix.Begin(48000, 8)
			mix.Add(&stream, sampling.Pos{}, 8363, 63, 15, true)
			return mix.sums[0]
		}

		want := sum(1, 0.25, 0)
		if want[0] != 0 || want[1] == 0 {
			t.Fatalf("expected a right-panned mono reference, got %v",
				want)
		}

		for _, pair := range []StereoFrame{{0, 0.5}, {0.5, 0}, {0.25, 0.25}} {
			if got := sum(2, pair[0], pair[1]); got != want {
				t.Errorf("card=%t sample %v: got %v, want %v",
					mix.card != nil,
					pair,
					got,
					want)
			}
		}
	}
}

func TestST3NativeCards(t *testing.T) {
	for _, bits := range []int{0, 8, 12, 16} {
		card := NewCardDAC(44100, 1, bits, false)
		mix := NewST3CardMixer(128+25, card, false)
		mix.Begin(44100, 1)
		mix.sums[0] = [2]int{4, -32768}
		mix.Render(make([]StereoFrame, 1))
		left, right := mix.history[7].Get(0), mix.history[7].Get(1)
		if (left != 0) != (bits == 16) || (right != 0) != (bits > 0) {
			t.Fatalf("%d-bit native stereo: %g, %g",
				bits,
				left,
				right)
		}
	}

	card := NewCardDAC(617400, 16, 16, false)
	mix := NewST3CardMixer(0xa0, card, true)
	mix.Begin(38587, 1)
	pos := mix.Add(st3Ramp{}, sampling.Pos{}, 8363, 63, 3, false)
	if pos.Phase() != uint32(110<<23) || mix.sums[0][0] >= mix.sums[0][1] || mix.sums[0][1] >= 0 {
		t.Fatalf("GF1 step or balance: %d, %v",
			pos.Phase(),
			mix.sums)
	}
}

func TestCardDAC(t *testing.T) {
	for _, bits := range []int{8, 12, 16} {
		card := NewCardDAC(44100, 1, bits, false)
		card.SetPlaybackRate(44100)
		want := volume.Volume(1) / volume.Volume(uint32(1)<<(bits-1))
		if pair := card.Process(StereoFrame{-2, 2}); pair != (StereoFrame{-1, 1 - want}) {
			t.Fatalf("%d-bit saturation %v",
				bits,
				pair)
		}
	}

	for _, clock := range [][2]int{
		{7000, 1},
		{617400, 16},
		{617400, 32},
		{1000000, 46},
	} {
		card := NewCardDAC(clock[0], clock[1], 8, true)
		card.SetPlaybackRate(48000)
		frames := make([]StereoFrame, 48000)
		for index := range frames {
			frames[index][0] = volume.Volume(index%113) / 113
		}

		other := slices.Clone(frames)
		card.Stereo(frames)
		if card.phase != int64(48000*(clock[0]%clock[1])) {
			t.Fatalf("fractional phase drift at %v: %d",
				clock,
				card.phase)
		}

		split := NewCardDAC(clock[0], clock[1], 8, true)
		for block := range slices.Chunk(other, 293) {
			split.SetPlaybackRate(48000)
			split.Stereo(block)
		}

		if frames[200][0] == 0 || frames[200][0] != frames[200][1] || !slices.Equal(frames, other) {
			t.Fatalf("mono or block discontinuity at %v",
				clock)
		}
	}
}

func TestST3Clock(t *testing.T) {
	mix := NewST3Mixer(0xa0, true)
	frames := 0
	for range 137 {
		frames += mix.TickSamples(48000, 137)
	}

	if frames != 137*401*48000/22000 {
		t.Fatalf("lost tick phase: %d frames",
			frames)
	}

	render := func(proStereo bool, lengths ...int) []StereoFrame {
		stream := NewST3Mixer(0xa0, proStereo)
		var result []StereoFrame
		var pos sampling.Pos
		for _, length := range lengths {
			stream.Begin(48000, length)
			pos = stream.Add(st3Ramp{}, pos, 8362, 63, 15, true)
			block := make([]StereoFrame, length)
			stream.Render(block)
			result = append(result, block...)
		}

		return result
	}

	whole := render(true, 960)
	if whole[959][1] == 0 || whole[959][0] != 0 || !slices.Equal(whole, render(true, 127, 512, 321)) {
		t.Fatal("driver phase or channel isolation changed across blocks")
	}

	strict := render(false, 960)
	if strict[959][0] == 0 || !slices.Equal(strict, render(false, 2, 125, 512, 321)) {
		t.Fatal("SB16 dropped a byte between blocks")
	}

	for _, frame := range strict {
		if frame[0] != frame[1] {
			t.Fatal("SB16 honored the SB Pro stereo bit")
		}
	}
}

func TestST3SB16ByteOrder(t *testing.T) {
	mix := NewST3Mixer(128+25, false)
	mix.Begin(48000, 2)
	mix.sums[0] = [2]int{64, -64}
	mix.Render(make([]StereoFrame, 2))
	if !mix.pendingByte || mix.history[7].Get(0) != -0.125 || mix.history[7].Get(1) != -0.125 {
		t.Fatal("expected first DMA byte on both outputs")
	}

	mix.Begin(48000, 1)
	mix.Render(make([]StereoFrame, 1))
	if mix.pendingByte || mix.history[7].Get(0) != 0.125 || mix.history[7].Get(1) != 0.125 {
		t.Fatal("expected second DMA byte on both outputs")
	}
}

func TestST3PaulaMix(t *testing.T) {
	render := func(model sampling.PaulaModel, rate int, blocks ...int) []StereoFrame {
		mix := NewST3PaulaMixer(0xa0, model)
		var result []StereoFrame
		for _, length := range blocks {
			mix.Begin(rate, length)
			for idx := range mix.sums {
				mix.sums[idx][0] = 100
			}

			block := make([]StereoFrame, length)
			mix.Render(block)
			result = append(result, block...)
		}

		return result
	}

	for _, rate := range []int{8000, 44100, 48000, 96000} {
		whole := render(sampling.PaulaA500, rate, 512)
		if whole[511][0] == 0 || whole[511][1] != 0 || !slices.Equal(whole, render(sampling.PaulaA500, rate, 1, 13, 498)) {
			t.Fatalf("Paula lost routing or phase across blocks at %d",
				rate)
		}

		if slices.Equal(whole, render(sampling.PaulaA1200, rate, 512)) {
			t.Fatalf("Paula model did not affect the mixed signal at %d",
				rate)
		}
	}
}
