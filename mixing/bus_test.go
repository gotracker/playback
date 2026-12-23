package mixing

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
)

type busTestEffect struct {
	calls int
	add   volume.Volume
	gain  volume.Volume
}

func (effect *busTestEffect) prepare(int) (BusProcessor, error) { return effect, nil }
func (*busTestEffect) TailFrames() int                          { return 0 }

func (effect *busTestEffect) Process(frames []volume.StaticMatrix) {
	effect.calls++
	for index := range frames {
		frames[index][0] = (frames[index][0] + effect.add) * effect.gain
	}
}

func TestBusFanOut(t *testing.T) {
	first := &busTestEffect{gain: 1, add: 1}
	second := &busTestEffect{gain: 2}
	shared := &busTestEffect{gain: 0.5}
	master := &busTestEffect{gain: 1, add: 3}
	left := BusMatrix{{1}}
	graph, err := NewBusGraph([]Bus{
		{Kind: MasterBus, Channels: 2, Effects: []BusEffect{master.prepare}},
		{Kind: InstrumentBus, Channels: 1, Effects: []BusEffect{first.prepare, second.prepare}, Sends: []BusSend{{To: 2, Matrix: left}, {To: 3, Matrix: left}}},
		{Kind: GroupBus, Channels: 1, Sends: []BusSend{{To: 0, Matrix: left}}},
		{Kind: AuxiliaryBus, Channels: 1, Effects: []BusEffect{shared.prepare}, Sends: []BusSend{{To: 0, Matrix: BusMatrix{{}, {1}}}}},
	}, 16)
	if err != nil {
		t.Fatal(err)
	}

	plan, err := graph.PrepareSources(SourceRoutes{Slots: map[int][]BusSend{0: {{To: 1, Matrix: left}}, 1: {{To: 3, Matrix: left}}}})
	if err != nil {
		t.Fatal(err)
	}

	if err := graph.SetSources(plan); err != nil {
		t.Fatal(err)
	}

	src := &testStream{value: volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, 0}}}
	bus := StereoMixer{Graph: graph}
	bus.Begin(16, 1)
	for slot := range 2 {
		if next := bus.MixVoice(slot, panning.CenterAhead, src, src, sampling.Pos{}, 0.5); next.Pos != 8 {
			t.Fatal(next)
		}
	}

	bus.ApplyMaster(.25)
	if src.calls != 32 || first.calls != 1 || second.calls != 1 || shared.calls != 1 || master.calls != 1 {
		t.Fatal("voice or shared effect processed more than once")
	}

	var reference StereoMixer
	reference.Begin(1, 1)
	reference.MixVoice(0, panning.CenterAhead, src, src, sampling.Pos{}, 1)
	dry := reference.Frames[0][0]
	insert := (dry + 1) * 2
	want := StereoFrame{(insert + 3) * .25, (dry + insert) * .5 * .25}
	for _, frame := range bus.Frames {
		if frame != want {
			t.Fatalf("got %v, want %v", frame, want)
		}
	}
}

func TestBusMasterRamp(t *testing.T) {
	effect := &busTestEffect{add: 1, gain: 1}
	graph, err := NewBusGraph([]Bus{{Kind: MasterBus, Channels: 2, Effects: []BusEffect{effect.prepare}}}, 3)
	if err != nil {
		t.Fatal(err)
	}

	bus := StereoMixer{Graph: graph}
	bus.Begin(3, 0.5)
	bus.ApplyMasterRamp(0, []volume.Volume{1, 0.5})
	want := []StereoFrame{{0.75, 0.25}, {0.375, 0.125}, {}}
	if effect.calls != 1 || !slices.Equal(bus.Frames, want) {
		t.Fatalf("post-effect master fade: got %v, want %v",
			bus.Frames,
			want)
	}
}

func TestBusMonoDACGain(t *testing.T) {
	graph, err := NewBusGraph([]Bus{{Kind: MasterBus, Channels: 2}}, 2)
	if err != nil {
		t.Fatal(err)
	}

	bus := StereoMixer{Graph: graph}
	bus.Begin(2, 1)
	dac := NewCardDAC(22050, 1, 8, true)
	dac.SetPlaybackRate(22050)
	if !bus.ApplyMonoDAC(dac) {
		t.Fatal("missing graph DAC")
	}

	bus.Frames[0], bus.Frames[1] = StereoFrame{1.0 / 64, 0}, StereoFrame{0, 1.0 / 64}
	bus.ApplyMasterRamp(0.25, []volume.Volume{0.5})
	want := []StereoFrame{{1.0 / 256, 1.0 / 256}, {1.0 / 512, 1.0 / 512}}
	if !slices.Equal(bus.Frames, want) {
		t.Fatalf("master gain must follow quantization: got %v, want %v",
			bus.Frames,
			want)
	}

	bus.Begin(1, 1)
	bus.Frames[0] = StereoFrame{1, 0}
	bus.ApplyMaster(1)
	if bus.Frames[0] != (StereoFrame{1, 0}) {
		t.Fatal("mono DAC leaked into the next block")
	}

	bus.Graph, err = NewBusGraph([]Bus{{Kind: MasterBus, Channels: 1}}, 1)
	if err != nil {
		t.Fatal(err)
	}

	bus.Begin(1, 1)
	bus.ApplyMonoDAC(dac)
	bus.Frames[0] = StereoFrame{0.5, 0.5}
	bus.ApplyMaster(1)
	master, _ := bus.Graph.MasterFrames()
	if master[0][0] != 0.5 || bus.Frames[0] != (StereoFrame{0.5 * volume.StereoCoeff, 0.5 * volume.StereoCoeff}) {
		t.Fatal("mono master converted to stereo twice")
	}
}

func TestBusTail(t *testing.T) {
	left := BusMatrix{{1}}
	graph, err := NewBusGraph([]Bus{
		{Kind: MasterBus, Channels: 2, Effects: []BusEffect{Delay(1, 1, 0)}},
		{Kind: AuxiliaryBus, Channels: 1, Effects: []BusEffect{Delay(3, 2, 0.5)}, Sends: []BusSend{{To: 0, Matrix: left}}},
		{Kind: AuxiliaryBus, Channels: 1, Effects: []BusEffect{Delay(2, 1, 0)}, Sends: []BusSend{{To: 0, Matrix: left}}},
		{Kind: AuxiliaryBus, Channels: 1, Effects: []BusEffect{Delay(100, 1, 0)}},
	}, 2)
	if err != nil {
		t.Fatal(err)
	}

	bus := StereoMixer{Graph: graph}
	bus.Begin(2, 1)
	for _, index := range []int{1, 2, 3} {
		graph.nodes[index].frames[0][0] = 1
	}
	bus.ApplyMaster(.5)
	if graph.TailFrames() != 6 {
		t.Fatalf("tail after one trailing silent frame: %d",
			graph.TailFrames())
	}

	var tail []StereoFrame
	for bus.Drain() {
		tail = append(tail, bus.Frames...)
		if len(tail) > 6 {
			t.Fatal("tail did not terminate")
		}
	}

	if !slices.Equal(tail, []StereoFrame{{}, {0.5}, {0.5}, {}, {}, {.25}}) || graph.TailFrames() != 0 {
		t.Fatal(tail, graph.TailFrames())
	}

	bus.Begin(2, 1)
	bus.ApplyMaster(1)
	if bus.Drain() || bus.Frames[0] != (StereoFrame{}) {
		t.Fatal("silence restarted tail")
	}
}

func TestSpatialMatrix(t *testing.T) {
	const center = volume.StereoCoeff
	for _, test := range []struct {
		outputs int
		azimuth float64
		want    volume.StaticMatrix
	}{
		{1, math.Pi, volume.StaticMatrix{1}},
		{2, 0, volume.StaticMatrix{center, center}},
		{2, -math.Pi / 2, volume.StaticMatrix{1}},
		{2, math.Pi / 2, volume.StaticMatrix{0, 1}},
		{4, 0, volume.StaticMatrix{center, center}},
		{4, math.Pi, volume.StaticMatrix{0, 0, center, center}},
		{4, -math.Pi * 0.75, volume.StaticMatrix{0, 0, 1}},
		{4, math.Pi * 0.75, volume.StaticMatrix{0, 0, 0, 1}},
	} {
		matrix, err := SpatialMatrix(2, test.outputs, test.azimuth, 2)
		if err != nil {
			t.Fatal(err)
		}

		for channel, want := range test.want {
			if matrix[channel] != (volume.StaticMatrix{want / 8, want / 8}) {
				t.Fatalf("layout %d angle %g: %v",
					test.outputs,
					test.azimuth,
					matrix)
			}
		}
	}

	if _, err := SpatialMatrix(2, 3, 0, 1); err == nil {
		t.Fatal("accepted unsupported layout")
	}

	if _, err := SpatialMatrix(2, 4, math.NaN(), 1); err == nil {
		t.Fatal("accepted invalid angle")
	}
}

func TestQuadMaster(t *testing.T) {
	rear, err := SpatialMatrix(2, 4, math.Pi, 1)
	if err != nil {
		t.Fatal(err)
	}
	graph, err := NewBusGraph([]Bus{
		{Kind: GroupBus, Channels: 4, Sends: []BusSend{{To: 1, Matrix: BusMatrix{{}, {}, {0, 0, 1}, {0, 0, 0, -1}}}}},
		{Kind: MasterBus, Channels: 4},
	}, 1)
	if err != nil {
		t.Fatal(err)
	}

	plan, err := graph.PrepareSources(SourceRoutes{Slots: map[int][]BusSend{0: {{To: 0, Matrix: rear}}}})
	if err != nil {
		t.Fatal(err)
	}

	if err := graph.SetSources(plan); err != nil {
		t.Fatal(err)
	}

	src := &testStream{value: volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{1}}}
	bus := StereoMixer{Graph: graph}
	bus.Begin(3, 1)
	bus.MixVoice(0, panning.CenterAhead, src, src, sampling.Pos{}, 1)
	bus.ApplyMaster(0.5)
	frames, channels := graph.MasterFrames()
	if channels != 4 || len(frames) != 3 {
		t.Fatal(channels, len(frames))
	}

	for index, frame := range frames {
		if frame[0] != 0 || frame[1] != 0 || frame[2] <= 0 || frame[3] != -frame[2] || bus.Frames[index] != (StereoFrame{frame[2] / 2, frame[3] / 2}) {
			t.Fatal("unexpected native quad or stereo fold", frame, bus.Frames[index])
		}
	}
}

func TestBusReverbIndependentTails(t *testing.T) {
	room, err := Reverb(48000, 50*time.Millisecond)(2)
	if err != nil {
		t.Fatal(err)
	}

	frames := make([]volume.StaticMatrix, 3401)
	frames[0][0] = 1
	frames[1000][1] = 1
	room.Process(frames[:1000])
	room.Process(frames[1000:])
	if frames[1493][0] == 0 || frames[2516][1] == 0 {
		t.Fatal("expected both channels to produce their own early reflections")
	}

	for index := room.TailFrames() + 1; index < len(frames); index++ {
		if frames[index][0] != 0 {
			t.Fatalf("right input prolonged left reverb at frame %d: %g",
				index,
				frames[index][0])
		}
	}
}

func TestBusSharedReverb(t *testing.T) {
	const rate = 8000
	const frames = rate / 2
	prepare := Reverb(rate, 500*time.Millisecond)
	stereo := BusMatrix{{1}, {0, 1}}
	graph, err := NewBusGraph([]Bus{
		{Kind: MasterBus, Channels: 2},
		{Kind: AuxiliaryBus, Channels: 2, Effects: []BusEffect{prepare}, Sends: []BusSend{{To: 0, Matrix: stereo}}},
	}, 129)
	if err != nil {
		t.Fatal(err)
	}

	plan, err := graph.PrepareSources(SourceRoutes{Slots: map[int][]BusSend{0: {{To: 1, Matrix: stereo}}, 1: {{To: 1, Matrix: stereo}}}})
	if err != nil {
		t.Fatal(err)
	}

	if err := graph.SetSources(plan); err != nil {
		t.Fatal(err)
	}

	bus := StereoMixer{Graph: graph, Frames: make([]StereoFrame, 0, 129)}
	src := &testStream{value: volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, -1}}}
	bus.Begin(1, 1)
	for slot := range 2 {
		bus.MixVoice(slot, panning.CenterAhead, src, src, sampling.Pos{}, 1)
	}

	bus.ApplyMaster(1)
	if bus.Frames[0] != (StereoFrame{}) || graph.TailFrames() != frames {
		t.Fatal("dry signal in wet-only mix or incorrect decay length")
	}

	reference, err := prepare(2)
	if err != nil {
		t.Fatal(err)
	}

	want := make([]volume.StaticMatrix, frames+1)
	want[0] = volume.StaticMatrix{2 * graph.scratch[0][0], 2 * graph.scratch[0][1]}
	reference.Process(want)
	position := 0
	var early, late float64
	for bus.Drain() {
		for _, frame := range bus.Frames {
			position++
			if frame != (StereoFrame{want[position][0], want[position][1]}) {
				t.Fatalf("shared return diverged at %d",
					position)
			}

			energy := float64(frame[0]*frame[0] + frame[1]*frame[1])
			if position <= frames/2 {
				early += energy
			} else {
				late += energy
			}
		}
	}

	if position != frames || !(early > late && late > 0) {
		t.Fatal(position, early, late)
	}

	if allocs := testing.AllocsPerRun(50, func() {
		bus.Begin(129, 1)
		bus.MixVoice(0, panning.CenterAhead, src, src, sampling.Pos{}, 1)
		bus.ApplyMaster(1)
	}); allocs != 0 {
		t.Fatalf("prepared graph allocated %g objects",
			allocs)
	}
}

func TestBusSourceLevels(t *testing.T) {
	graph, err := NewBusGraph([]Bus{
		{Kind: MasterBus, Channels: 2},
		{Kind: AuxiliaryBus, Channels: 1, Sends: []BusSend{{To: 0, Matrix: BusMatrix{{-0.5}}}}},
		{Kind: InstrumentBus, Channels: 2, Sends: []BusSend{{To: 1, Matrix: BusMatrix{{0, 0.25}}}}},
		{Kind: GroupBus, Channels: 1},
	}, 1)
	if err != nil {
		t.Fatal(err)
	}

	plan, err := graph.PrepareSources(SourceRoutes{Slots: map[int][]BusSend{
		0: {{To: 2, Matrix: BusMatrix{{}, {0, 2}}}},
		1: {{To: 0, Matrix: BusMatrix{{-0.75}}}, {To: 1, Matrix: BusMatrix{{1}}}},
		2: {{To: 3, Matrix: BusMatrix{{1}}}},
		3: nil,
	}})
	if err != nil || graph.SetSources(plan) != nil {
		t.Fatal(err)
	}

	graph.begin(1, nil)
	for slot, want := range [][2]float64{{0, 0.25}, {0.75, 0.5}, {}, {}, {1, 0}} {
		dry, wet := graph.SourceLevels(slot, nil)
		if dry != want[0] || wet != want[1] {
			t.Fatal(slot, dry, wet, want)
		}
	}
}

func TestBusCompilation(t *testing.T) {
	master := Bus{Kind: MasterBus, Channels: 2}
	stereo := BusMatrix{{1, 0}, {0, -0.5}}
	buses := []Bus{
		master,
		{Kind: GroupBus, Channels: 2, Sends: []BusSend{{To: 0, Matrix: stereo}}},
		{Kind: InstrumentBus, Channels: 2, Sends: []BusSend{{To: 1, Matrix: stereo}, {To: 2}}},
		{Kind: AuxiliaryBus, Channels: 1, Sends: []BusSend{{To: 1, Matrix: BusMatrix{{1}, {1}}}}},
	}

	graph, err := NewBusGraph(buses, 64)
	if err != nil {
		t.Fatal(err)
	}

	buses[2].Sends[0].Matrix[0][0] = 0
	if !slices.Equal(graph.order, []int{2, 3, 1, 0}) || !slices.Equal(graph.nodes[2].taps, []busTap{{1, 0, 0, 1}, {1, 1, 1, -0.5}}) {
		t.Fatal(graph.order, graph.nodes[2].taps)
	}

	routes := map[int][]BusSend{5: {{To: 2, Matrix: stereo}}, 6: nil}
	plan, err := graph.PrepareSources(SourceRoutes{Slots: routes})
	if err != nil {
		t.Fatal(err)
	}

	routes[5][0].Matrix[0][0] = 0
	if err := graph.SetSources(plan); err != nil || plan.slots[5][0].gain != 1 {
		t.Fatal("source plan was not retained independently", err)
	}

	other, err := NewBusGraph([]Bus{master}, 64)
	if err != nil || other.SetSources(plan) == nil {
		t.Fatal("expected graph-specific source plan", err)
	}
}

type instrumentStream struct{ testStream }

func (instrumentStream) InstrumentNumber() int { return 7 }

func TestBusPlanKeepsDelay(t *testing.T) {
	identity := BusMatrix{{1}, {0, 1}}
	graph, err := NewBusGraph([]Bus{
		{Kind: MasterBus, Channels: 2},
		{Kind: AuxiliaryBus, Channels: 2, Effects: []BusEffect{Delay(2, 1, 0)}, Sends: []BusSend{{To: 0, Matrix: identity}}},
	}, 16)
	if err != nil {
		t.Fatal(err)
	}

	routes := SourceRoutes{Instruments: map[int][]BusSend{7: {{To: 1, Matrix: identity}}}}
	send, err := graph.PrepareSources(routes)
	if err != nil {
		t.Fatal(err)
	}

	routes.Slots = map[int][]BusSend{3: nil}
	mute, err := graph.PrepareSources(routes)
	if err != nil {
		t.Fatal(err)
	}

	bus := StereoMixer{Graph: graph}
	src := &instrumentStream{}
	src.value = volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, -1}}
	render := func(plan *SourcePlan) StereoFrame {
		if err := graph.SetSources(plan); err != nil {
			t.Fatal(err)
		}

		bus.Begin(1, 1)
		bus.MixVoice(3, panning.CenterAhead, src, src, sampling.Pos{}, 1)
		bus.ApplyMaster(1)
		return bus.Frames[0]
	}

	dry := render(nil)
	if dry == (StereoFrame{}) || render(send) != (StereoFrame{}) || render(mute) != (StereoFrame{}) || render(mute) != dry || bus.Drain() {
		t.Fatal("slot override lost the pending echo or generated a new one")
	}

	if allocs := testing.AllocsPerRun(100, func() {
		render(send)
		render(mute)
		render(mute)
	}); allocs != 0 {
		t.Fatalf("prepared plan changes allocated %g objects",
			allocs)
	}
}

func TestBusSourcePublication(t *testing.T) {
	graph, err := NewBusGraph([]Bus{{Kind: MasterBus, Channels: 2}}, 16)
	if err != nil {
		t.Fatal(err)
	}

	muted := SourceRoutes{Slots: map[int][]BusSend{0: nil, 1: nil}}
	bus := StereoMixer{Graph: graph}
	src := &testStream{value: volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{1}}}
	render := func() {
		bus.MixVoice(0, panning.CenterAhead, src, src, sampling.Pos{}, 1)
		bus.MixVoice(1, panning.CenterAhead, src, src, sampling.Pos{}, 1)
		bus.ApplyMaster(1)
	}

	bus.Begin(16, 1)
	plan, err := graph.PrepareSources(muted)
	if err != nil || graph.SetSources(plan) != nil {
		t.Fatal("could not publish next plan", err)
	}

	render()
	want := bus.Frames[0]
	if want == (StereoFrame{}) {
		t.Fatal("new plan applied before next Begin")
	}

	bus.Begin(16, 1)
	render()
	if bus.Frames[0] != (StereoFrame{}) || src.calls != 64 {
		t.Fatal("muting skipped source advancement or left audio")
	}

	done := make(chan error, 1)
	go func() {
		for range 300 {
			next, err := graph.PrepareSources(muted)
			if err != nil {
				done <- err
				return
			}

			if err := graph.SetSources(next); err != nil {
				done <- err
				return
			}

			if err := graph.SetSources(nil); err != nil {
				done <- err
				return
			}
		}

		done <- nil
	}()
	for range 300 {
		bus.Begin(16, 1)
		render()
		if got := bus.Frames[0]; got != want && got != (StereoFrame{}) {
			t.Fatal("plan changed between voices", got)
		}
	}

	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestBusRejectsInvalidRouting(t *testing.T) {
	master := Bus{Kind: MasterBus, Channels: 2}
	mono := func(to int, gain volume.Volume) Bus {
		return Bus{Channels: 1, Sends: []BusSend{{To: to, Matrix: BusMatrix{{gain}}}}}
	}

	for _, buses := range [][]Bus{
		nil, {master, master}, {master, {Channels: 3}}, {master, mono(3, 1)},
		{master, mono(1, 1)}, {master, mono(2, 1), mono(1, -1)},
		{master, mono(0, volume.Volume(math.NaN()))},
		{master, {Channels: 1, Sends: []BusSend{{To: 0, Matrix: BusMatrix{{0, 1}}}}}},
	} {
		if _, err := NewBusGraph(buses, 32); err == nil {
			t.Fatalf("accepted invalid buses: %+v", buses)
		}
	}
}
