package convolution

import (
	"math"
	"testing"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
)

func TestConvolutionReturn(t *testing.T) {
	response := make([]volume.Volume, 4099)
	response[0], response[128], response[4098] = 0.25, 0.5, -0.125
	graph, err := mixing.NewBusGraph([]mixing.Bus{
		{Kind: mixing.MasterBus, Channels: 2, Effects: []mixing.BusEffect{New(response)}},
	}, 97)
	if err != nil {
		t.Fatal(err)
	}

	clear(response)
	bus := mixing.StereoMixer{Graph: graph, Frames: make([]mixing.StereoFrame, 0, 97)}
	bus.Begin(1, 1)
	bus.Frames[0] = mixing.StereoFrame{1, -2}
	bus.ApplyMaster(1)
	if bus.Frames[0] != (mixing.StereoFrame{0.25, -0.5}) || graph.TailFrames() != 4098 {
		t.Fatal("response changed after preparation or introduced latency")
	}

	position := 0
	for bus.Drain() {
		for _, frame := range bus.Frames {
			position++
			var want float64
			switch position {
			case 128:
				want = 0.5
			case 4098:
				want = -0.125
			}

			if !(math.Abs(float64(frame[0])-want) < 1e-6 && math.Abs(float64(frame[1])+2*want) < 1e-6) {
				t.Fatalf("unexpected convolution return %v at frame %d",
					frame,
					position)
			}
		}
	}

	if position != 4098 {
		t.Fatalf("tail length: %d",
			position)
	}
}

type pulse struct{}

func (pulse) GetSample(pos sampling.Pos) volume.Matrix {
	sample := volume.Matrix{Channels: 2}
	if pos.Pos == 0 {
		sample.StaticMatrix[0] = 1
	}

	return sample
}

func (pulse) ApplyFilter(sample volume.Matrix) volume.Matrix { return sample }

func TestConvolutionSilence(t *testing.T) {
	response := make([]volume.Volume, 153)
	response[135], response[152] = .7, .3
	graph, err := mixing.NewBusGraph([]mixing.Bus{
		{Kind: mixing.GroupBus, Channels: 2, Effects: []mixing.BusEffect{New(response)}, Sends: []mixing.BusSend{{To: 1, Matrix: mixing.BusMatrix{{1}, {0, 1}}}}},
		{Kind: mixing.MasterBus, Channels: 2, Effects: []mixing.BusEffect{mixing.Delay(11, 1, 0)}},
	}, 200)
	if err != nil {
		t.Fatal(err)
	}

	plan, err := graph.PrepareSources(mixing.SourceRoutes{Slots: map[int][]mixing.BusSend{
		0: {{To: 0, Matrix: mixing.BusMatrix{{1}}}},
	}})
	if err != nil || graph.SetSources(plan) != nil {
		t.Fatal("could not route pulse", err)
	}

	bus := mixing.StereoMixer{Graph: graph}
	bus.Begin(200, 1)
	bus.MixVoice(0, panning.CenterAhead, pulse{}, pulse{}, sampling.Pos{}, 1)
	bus.ApplyMaster(1)
	first, last := bus.Frames[146][0], bus.Frames[163][0]
	if !(first > 0 && math.Abs(float64(last/first)-3.0/7) < 1e-6) || graph.TailFrames() != 0 {
		t.Fatalf("echoes at 146 and 163: %g, %g; remaining tail %d",
			first,
			last,
			graph.TailFrames())
	}

	for _, frame := range bus.Frames[164:] {
		if frame != (mixing.StereoFrame{}) {
			t.Fatal("unexpected audio beyond impulse support", frame)
		}
	}
}

func TestConvolutionIdleRestart(t *testing.T) {
	response := make([]volume.Volume, 2*block+17)
	response[0], response[block+1], response[2*block+16] = 0.25, -0.5, 0.75
	effect, err := New(response)(2)
	if err != nil {
		t.Fatal(err)
	}

	frames := make([]volume.StaticMatrix, 4*block)
	frames[0][0] = 1
	frames[block][1] = 1
	effect.Process(frames)
	if frames[2*block+16][0] != 0.75 || frames[3*block+16][1] != 0.75 {
		t.Fatal("lost a final tap while the other channel was silent")
	}

	engine := effect.(*processor)
	engine.samples[0] = 1
	clear(frames)
	effect.Process(frames[:block+5])
	if engine.samples[0] != 1 {
		t.Error("silent lanes used FFT scratch after their tails expired")
	}

	frames[0][0] = -1
	effect.Process(frames[:block-5])
	effect.Process(frames[block-5:])
	for index, frame := range frames {
		var want volume.Volume
		if index < len(response) {
			want = -response[index]
		}

		if !(math.Abs(float64(frame[0]-want)) < 1e-6) || frame[1] != 0 {
			t.Fatalf("restart frame %d: got %v, want [%g 0]", index, frame, want)
		}
	}
}

func BenchmarkConvolutionSilence(b *testing.B) {
	response := make([]volume.Volume, 48000)
	response[0], response[len(response)-1] = 1, 0.5
	effect, err := New(response)(2)
	if err != nil {
		b.Fatal(err)
	}

	frames := make([]volume.StaticMatrix, 960)
	b.ReportAllocs()
	for b.Loop() {
		effect.Process(frames)
	}
}

func TestInvalidResponses(t *testing.T) {
	for _, prepare := range []mixing.BusEffect{New(), New(nil), New([]volume.Volume{volume.Volume(math.NaN())}), New(nil, nil, nil)} {
		if _, err := prepare(2); err == nil {
			t.Fatal("invalid stereo impulse accepted")
		}
	}
}

func TestConvolution(t *testing.T) {
	responses := [][]volume.Volume{make([]volume.Volume, 1), make([]volume.Volume, 128), make([]volume.Volume, 129), make([]volume.Volume, 711)}
	for channel, response := range responses {
		for index := range response {
			response[index] = volume.Volume((index*7+channel)%17-9) / 97
		}
	}
	effect, err := New(responses...)(4)
	if err != nil || effect.TailFrames() != 710 {
		t.Fatal(err)
	}

	input := make([]volume.StaticMatrix, 1571)
	for index := range input {
		for channel := range responses {
			input[index][channel] = volume.Volume((index+channel*3)%13-6) / 21
		}
	}

	frames := make([]volume.StaticMatrix, len(input)+effect.TailFrames())
	copy(frames, input)
	sizes := [...]int{1, 127, 19, 259, 128, 65}
	start := 0
	for step := 0; start < len(frames); step++ {
		end := min(start+sizes[step%len(sizes)], len(frames))
		effect.Process(frames[start:end])
		start = end
	}

	for index, frame := range frames {
		for channel, response := range responses {
			if index >= len(input)+len(response)-1 && frame[channel] != 0 {
				t.Fatalf("residual after response at frame %d channel %d",
					index,
					channel)
			}

			var want float64
			for tap, weight := range response {
				if source := index - tap; source >= 0 && source < len(input) {
					want += float64(weight) * float64(input[source][channel])
				}
			}

			if diff := math.Abs(float64(frame[channel]) - want); !(diff < 1e-6) {
				t.Fatalf("frame %d channel %d: got %g, want %g",
					index,
					channel,
					frame[channel],
					want)
			}
		}
	}
	if allocs := testing.AllocsPerRun(50, func() { effect.Process(frames[:257]) }); allocs != 0 {
		t.Fatalf("convolution allocated %g objects",
			allocs)
	}
}
