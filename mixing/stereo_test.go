package mixing

import (
	"testing"
	"time"

	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
)

type testStream struct {
	value volume.Matrix
	calls int
}

func (s *testStream) GetSample(pos sampling.Pos) volume.Matrix {
	return s.value
}

func (s *testStream) ApplyFilter(x volume.Matrix) volume.Matrix {
	s.calls++
	return x
}

func TestSampleOffsetsRenderPeriod(t *testing.T) {
	var offsets SampleOffsets
	offsets.SetRenderPeriod(4, 2)
	for _, frame := range []int{0, 1, 5} {
		offsets.Add(frame, StereoFrame{8.0 / MixScale, -8.0 / MixScale})
	}

	stem := make(MixBuffer, 8)
	offsets.MixStem(stem)
	for frame, units := range []volume.Volume{7, 13, 12, 11, 10, 16, 15, 14} {
		if stem[frame].Get(0) != units/MixScale || stem[frame].Get(1) != -units/MixScale {
			t.Fatalf("frame %d: got %v, want +/-%g",
				frame,
				stem[frame],
				units/MixScale)
		}
	}
}

func TestSampleOffsets(t *testing.T) {
	for _, test := range []struct{ input, want int64 }{
		{1, 0},
		{255, 254},
		{256, 255},
		{257, 255},
	} {
		for _, sign := range []int64{-1, 1} {
			if got := decayOffset(sign * test.input); got != sign*test.want {
				t.Fatalf("decay of %d = %d, want %d",
					sign*test.input,
					got,
					sign*test.want)
			}
		}
	}

	var dry, send SampleOffsets
	for _, offsets := range []*SampleOffsets{&dry, &send} {
		for _, frame := range []int{510, 511, 512} {
			offsets.Add(frame, StereoFrame{8.0 / MixScale, -8.0 / MixScale})
		}
	}

	var bus StereoMixer
	bus.Begin(514, 1)
	bus.SetMixProfile(panning.Compatible)
	bus.BeginIntegerMix()
	bus.FinishIntegerMix(&dry)
	stem := make(MixBuffer, 514)
	send.MixStem(stem)
	for frame, sample := range bus.Frames {
		var want volume.Volume
		if frame >= 510 {
			want = [...]volume.Volume{7, 13, 19, 17}[frame-510] / MixScale
		}

		if sample != (StereoFrame{want, -want}) || stem[frame].Channels != 2 || stem[frame].Get(0) != want || stem[frame].Get(1) != -want {
			t.Fatalf("frame %d: dry %v stem %v want +/-%g",
				frame,
				sample,
				stem[frame],
				want)
		}
	}

	if dry.Pending() != 17 || send.Pending() != 17 {
		t.Fatalf("pending dry=%d send=%d",
			dry.Pending(),
			send.Pending())
	}

	dry.MixStem(make(MixBuffer, 16))
	if dry.Pending() != 1 || send.Pending() != 17 {
		t.Fatal("draining dry offsets affected an independent send")
	}

	dry.MixStem(make(MixBuffer, 1))
	if dry.Active() || dry.Pending() != 0 {
		t.Fatal("offset did not drain on the last frame")
	}
}

func TestIntegerMonoDAC(t *testing.T) {
	var bus StereoMixer
	bus.Begin(1, 1)
	bus.SetMixProfile(panning.Compatible)
	bus.BeginIntegerMix()
	bus.integer[0] = mixFrame{(1 << 25) - 1, (1 << 25) + 1}
	bus.FinishIntegerMix(&SampleOffsets{})
	dac := NewCardDAC(22050, 1, 8, true)
	dac.SetPlaybackRate(22050)
	if !bus.ApplyMonoDAC(dac) {
		t.Fatal("missing mono DAC")
	}

	bus.UseIntegerOutput()
	bus.ApplyMaster(0.5 + 1.0/16384)
	pcm := bus.AppendPCM16LE(nil)
	if pcm[0] != 1 || pcm[1] != 16 || pcm[0] != pcm[2] || pcm[1] != pcm[3] {
		t.Fatalf("pre-DAC sums restored stereo: %x",
			pcm)
	}
}

func TestIntegerStereoWidthPrecision(t *testing.T) {
	var bus StereoMixer
	bus.Begin(2, 0.5)
	bus.SetMixProfile(panning.Compatible)
	bus.BeginIntegerMix()
	const base = 1 << 25
	bus.integer[0] = mixFrame{base + 4095, base - 4097}
	bus.integer[1] = bus.integer[0]
	bus.FinishIntegerMix(&SampleOffsets{})
	bus.Frames[1] = StereoFrame{0.5, -0.5}
	bus.UseIntegerOutput()
	bus.ApplyMaster(1)
	if left, right := bus.Frames[0][0].ToIntSample(16), bus.Frames[0][1].ToIntSample(16); left != 8192 || right != 8191 {
		t.Fatalf("rounded before separation: %d, %d",
			left,
			right)
	}

	if bus.Frames[1] != (StereoFrame{0.25, -0.25}) {
		t.Fatalf("lost post-mix changes: %v",
			bus.Frames[1])
	}
}

func TestIntegerStemPrecision(t *testing.T) {
	const input, level = 32767.0 / 32768, 1025.0 / 4096
	const rounded = 33586176.0 / MixScale
	var bus StereoMixer
	bus.Begin(1, 1)
	bus.SetMixProfile(panning.Compatible)
	bus.BeginIntegerMix()
	bus.mixRampBlock(&StereoRamp{target: StereoFrame{level, level}}, 0, []volume.Volume{input}, []volume.Volume{-input})
	bus.mixRampBlock(&StereoRamp{target: StereoFrame{1, 1}}, 0, []volume.Volume{-rounded}, []volume.Volume{rounded})
	bus.FinishIntegerMix(&SampleOffsets{})
	if bus.Frames[0] != (StereoFrame{-1.0 / MixScale, 1.0 / MixScale}) {
		t.Fatalf("lost signed gain product before cancellation: %v",
			bus.Frames[0])
	}

	unity := &volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, 1}}
	stems := ChannelData{
		{
			Volume: 1,
			Data: MixBuffer{
				{
					Channels:     2,
					StaticMatrix: volume.StaticMatrix{input, -input},
				},
			},
		},
		{
			Volume:    1,
			PanMatrix: unity,
			Data: MixBuffer{
				{
					Channels:     2,
					StaticMatrix: volume.StaticMatrix{-rounded, rounded},
				},
			},
		},
	}

	ramp := StereoRamp{IntegerMixer: true, target: StereoFrame{level, level}}
	ramp.ApplyStem(&stems[0], unity)
	stems.UseIntegerStems()
	var flat MixBuffer
	check := func(want StereoFrame) {
		t.Helper()
		flat.Flatten(1, []ChannelData{stems})
		if got := (StereoFrame{flat[0].Get(0), flat[0].Get(1)}); got != want {
			t.Fatalf("flattened %v, want %v",
				got,
				want)
		}
	}

	check(bus.Frames[0])
	stems[0].Volume, stems[1].Volume = 0.5, 0.5
	check(StereoFrame{})
	stems[0].Volume, stems[1].Volume = 1, 0
	stems[0].Data[0].StaticMatrix = volume.StaticMatrix{0, 0}
	check(StereoFrame{})
	stems[0].Reset(1)
	if len(stems[0].residuals) != 0 {
		t.Fatal("reused stem retained previous gain residuals")
	}
}

func TestVoiceWorkersIncludeCaller(t *testing.T) {
	for _, count := range []int{1, 2, 4} {
		pool, err := NewVoiceWorkers(count, 4, 1)
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(pool.Close)
		if len(pool.helpers) != count-1 || len(pool.frames) != 4-4/count {
			t.Fatalf("width %d: got %d helpers and %d scratch frames",
				count,
				len(pool.helpers),
				len(pool.frames))
		}
	}
}

type countedRampStream struct {
	testStream
	ramp  StereoRamp
	calls int
}

func (stream *countedRampStream) StereoGainRamp() *StereoRamp {
	stream.calls++
	return &stream.ramp
}

func TestVoiceWorkersResolveRampOnce(t *testing.T) {
	const voices, frames = 8, 512
	pool, err := NewVoiceWorkers(4, voices, frames)
	if err != nil {
		t.Fatal(err)
	}

	defer pool.Close()
	var stats Telemetry
	bus := StereoMixer{Telemetry: &stats}
	bus.Begin(frames, 1)
	bus.SetMixProfile(panning.Compatible)
	bus.BeginIntegerMix()
	jobs := pool.Jobs(frames)
	var sources [voices]countedRampStream
	for slot := range sources {
		source := &sources[slot]
		source.value = volume.Matrix{
			Channels:     2,
			StaticMatrix: volume.StaticMatrix{0.125, -0.125},
		}

		source.ramp.target = StereoFrame{0.5, 0.5}
		jobs[slot] = VoiceJob{
			Slot:   slot,
			Source: source,
			Filter: source,
			Step:   1,
			Pan:    panning.CenterAhead,
		}
	}

	pool.Render(voices, &bus, nil, nil)
	bus.FinishIntegerMix(&SampleOffsets{})
	if stats.WorkerVoices == 0 || stats.BackgroundVoices == 0 {
		t.Fatal("no background voices rendered")
	}

	for slot, source := range sources {
		if source.calls != 1 || jobs[slot].Pos.Pos != frames {
			t.Fatalf("voice %d: %d ramp lookups, position %v",
				slot,
				source.calls,
				jobs[slot].Pos)
		}
	}

	if last := bus.Frames[frames-1]; last != (StereoFrame{0.5, -0.5}) {
		t.Fatalf("unexpected mixed sample: %v",
			last)
	}
}

func TestIntegerMixHeadroom(t *testing.T) {
	const voices, frames = 128, 512
	const level = 0.5 * 48 / 128
	pool, err := NewVoiceWorkers(2, voices, frames)
	if err != nil {
		t.Fatal(err)
	}

	defer pool.Close()
	var stats Telemetry
	bus := StereoMixer{Telemetry: &stats}
	bus.Begin(frames, 1)
	bus.SetMixProfile(panning.Compatible)
	bus.BeginIntegerMix()
	jobs := pool.Jobs(frames)
	stems := make(ChannelData, voices)
	unity := &volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, 1}}
	for slot := range jobs {
		source := &countedRampStream{}
		source.value = volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, -1}}
		source.ramp.target = StereoFrame{level, level}
		jobs[slot] = VoiceJob{Slot: slot, Source: source, Filter: source, Step: 1, Pan: panning.CenterAhead}
		stems[slot] = Data{Data: MixBuffer{source.value}, Volume: level, PanMatrix: unity}
	}

	pool.Render(voices, &bus, nil, nil)
	bus.FinishIntegerMix(&SampleOffsets{})
	stems.UseIntegerStems()
	var flat MixBuffer
	flat.Flatten(1, []ChannelData{stems})
	if stats.BackgroundVoices == 0 || bus.Frames[0] != (StereoFrame{24, -24}) || flat[0].Get(0) != 24 || flat[0].Get(1) != -24 {
		t.Fatalf("background voices %d, worker mix %v, stem mix %v",
			stats.BackgroundVoices,
			bus.Frames[0],
			flat[0])
	}

	bus.UseIntegerOutput()
	bus.ApplyMasterRamp(1.0/32, []volume.Volume{0.75})
	if bus.Frames[0] != (StereoFrame{18, -18}) || bus.Frames[1] != (StereoFrame{0.75, -0.75}) {
		t.Fatalf("master gain lost headroom: %v",
			bus.Frames[:2])
	}

	pcm := bus.AppendPCM16LE(nil)
	if pcm[0] != 0xff || pcm[1] != 0x7f || pcm[2] != 0 || pcm[3] != 0x80 {
		t.Fatalf("incorrect clipping: %x",
			pcm[:4])
	}
}

func TestAdaptiveVoiceWorkers(t *testing.T) {
	pool, err := NewVoiceWorkers(4, 11, 960)
	if err != nil {
		t.Fatal(err)
	}

	defer pool.Close()
	var stats Telemetry
	bus := StereoMixer{Telemetry: &stats}
	var reference StereoMixer
	for _, test := range []struct {
		voices, frames, background int
	}{
		{3, 960, 0},
		{6, 160, 0},
		{8, 160, 4},
		{11, 160, 7},
		{11, 960, 8},
		{1, 960, 0},
	} {
		bus.Begin(test.frames, 1)
		reference.Begin(test.frames, 1)
		bus.Frames[0] = StereoFrame{0.75, -0.2}
		reference.Frames[0] = bus.Frames[0]
		jobs := pool.Jobs(test.frames)[:test.voices]
		for slot := range jobs {
			source := &testStream{value: volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{volume.Volume(slot-4) / 11}}}
			jobs[slot] = VoiceJob{Slot: slot, Source: source, Filter: source, Step: 1, Pan: panning.CenterAhead}
			reference.MixVoice(slot, panning.CenterAhead, source, source, sampling.Pos{}, 1)
		}

		before := stats.BackgroundVoices
		pool.Render(test.voices, &bus, nil, nil)
		if got := stats.BackgroundVoices - before; got != uint64(test.background) {
			t.Fatalf("%d voices, %d frames: got %d background jobs, want %d",
				test.voices,
				test.frames,
				got,
				test.background)
		}

		for index, frame := range reference.Frames {
			if bus.Frames[index] != frame {
				t.Fatalf("%d voices, frame %d: got %v, want %v",
					test.voices,
					index,
					bus.Frames[index],
					frame)
			}
		}
	}
}

func TestWorkerSchedule(t *testing.T) {
	pool, err := NewVoiceWorkers(4, 8, 960)
	if err != nil {
		t.Fatal(err)
	}

	defer pool.Close()
	budget := 20 * time.Millisecond
	var queued int64
	pool.SetPlaybackQueue(func() int64 { return queued })
	check := func(ahead int64, elapsed time.Duration, want int) {
		t.Helper()
		queued = ahead
		pool.BeginTick(960, false)
		if got := pool.width(8, 960, 8); got != want {
			t.Fatalf("queued %d last %.2f average %.2f: width %d, want %d",
				queued,
				pool.schedule.last,
				pool.schedule.average,
				got,
				want)
		}

		pool.schedule.observe(elapsed, budget)
	}

	check(4000, time.Millisecond, 1)
	check(480, time.Millisecond, 2)
	check(0, time.Millisecond, 4)
	if pool.width(2, 160, 2) != 1 {
		t.Fatal("queue pressure dispatched a tiny batch")
	}

	for _, width := range []int{4, 3, 2} {
		for range 3 {
			check(960, time.Millisecond, width)
		}

		check(960, time.Millisecond, width-1)
	}

	check(4000, 4*time.Millisecond, 1)
	budget = 3 * time.Millisecond
	check(4000, time.Millisecond, 1)
	budget = 20 * time.Millisecond
	check(4000, 16*time.Millisecond, 1)
	check(4000, 21*time.Millisecond, 2)
	check(4000, time.Millisecond, 4)
	pool.SetPlaybackQueue(func() int64 { return queued })
	check(4000, 13*time.Millisecond, 1)
	check(4000, 13*time.Millisecond, 2)
	check(4000, 13*time.Millisecond, 3)
	check(4000, 13*time.Millisecond, 4)
	pool.SetPlaybackQueue(nil)
	if pool.width(8, 960, 8) != 4 {
		t.Fatal("offline rendering inherited the live limit")
	}
}

func TestWeightedVoiceWorkers(t *testing.T) {
	pool, err := NewVoiceWorkers(2, 6, 960)
	if err != nil {
		t.Fatal(err)
	}

	defer pool.Close()
	var stats Telemetry
	bus := StereoMixer{Telemetry: &stats}
	for _, test := range []struct {
		weights []uint8
		frames  int
		helpers uint64
	}{
		{[]uint8{1, 1}, 480, 0},
		{[]uint8{3, 3, 3, 3}, 160, 0},
		{[]uint8{7, 7}, 160, 1},
		{[]uint8{5, 5}, 480, 1},
		{[]uint8{5, 1, 1, 1, 1, 1}, 480, 5},
		{[]uint8{1, 1, 1, 1, 1, 5}, 480, 1},
		{[]uint8{5, 1, 1, 1, 1, 1}, 960, 3},
	} {
		bus.Begin(test.frames, 1)
		jobs := pool.Jobs(test.frames)[:len(test.weights)]
		for index, weight := range test.weights {
			source := &testStream{value: volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{1}}}
			jobs[index] = VoiceJob{Slot: index, Source: source, Filter: source, Weight: weight, Step: 1, Pan: panning.CenterAhead}
		}

		before := stats.BackgroundVoices
		pool.Render(len(jobs), &bus, nil, nil)
		if got := stats.BackgroundVoices - before; got != test.helpers {
			t.Fatalf("weights %v at %d frames: got %d background voices, want %d",
				test.weights,
				test.frames,
				got,
				test.helpers)
		}

		for index := range jobs {
			if jobs[index].Pos.Pos != test.frames {
				t.Fatalf("voice %d did not render exactly once",
					index)
			}
		}
	}
}

func TestQuadSeparationAfterSumming(t *testing.T) {
	for _, separation := range []float32{0, 0.5, 1, 1.5} {
		stem := func(input volume.StaticMatrix) Data {
			data := Data{Data: MixBuffer{{Channels: 4, StaticMatrix: input}}, Volume: 1,
				PanMatrix: volume.Matrix{Channels: 4, StaticMatrix: volume.StaticMatrix{1, 1, 1, 1}}}
			data.SetOutputSeparation(separation)
			return data
		}

		var mixed MixBuffer
		mixed.Flatten(1, []ChannelData{
			{stem(volume.StaticMatrix{1, -1, 0.5, -1})},
			{stem(volume.StaticMatrix{0, 1, 0.5, 0})},
		})
		side := volume.Volume(separation)
		want := volume.StaticMatrix{(1 + side) / 2, (1 - side) / 2, side, -side}
		if mixed[0].Channels != 4 || mixed[0].StaticMatrix != want {
			t.Fatalf("width %g: got %v want %v",
				separation,
				mixed[0],
				want)
		}
	}
}

func TestIntegerOutputSeparationReuse(t *testing.T) {
	input := volume.StaticMatrix{-13.5 / MixScale, 6.75 / MixScale, 6.75 / MixScale, -13.5 / MixScale}
	unity := volume.Matrix{Channels: 4, StaticMatrix: volume.StaticMatrix{1, 1, 1, 1}}
	var bus StereoMixer
	var mixed MixBuffer
	var first, second Data
	for _, test := range []struct {
		separation float32
		integer    bool
		want       volume.StaticMatrix
	}{
		{0.5, true, volume.StaticMatrix{-7.0 / MixScale, 1.0 / MixScale, 1.0 / MixScale, -7.0 / MixScale}},
		{1, true, volume.StaticMatrix{-13.0 / MixScale, 6.0 / MixScale, 6.0 / MixScale, -13.0 / MixScale}},
		{1, false, input},
	} {
		bus.Begin(1, test.separation)
		bus.Frames[0] = StereoFrame{input[0], input[1]}
		for _, stem := range []*Data{&first, &second} {
			stem.Reset(1)
			stem.Volume, stem.PanMatrix = 0.5, unity
			stem.Data[0] = volume.Matrix{Channels: 4, StaticMatrix: input}
		}

		if test.integer {
			bus.UseIntegerOutput()
			first.SetIntegerOutputSeparation(test.separation)
		}

		second.SetOutputSeparation(1)
		bus.ApplyMaster(1)
		mixed.Flatten(1, []ChannelData{{first}, {second}})
		if bus.Frames[0] != (StereoFrame{test.want[0], test.want[1]}) || mixed[0].Channels != 4 || mixed[0].StaticMatrix != test.want {
			t.Fatalf("width %g, integer %t: direct %g, premix %g, want %g",
				test.separation,
				test.integer,
				bus.Frames[0],
				mixed[0].StaticMatrix,
				test.want)
		}
	}
}

func TestOriginalRampPrecision(t *testing.T) {
	pan := panning.MakeStereoPosition(126, 0, 256)
	for _, original := range []bool{true, false} {
		ramp := StereoRamp{OriginalMix: original}
		ramp.Prepare(44100, 861, false, 100.0/16384, 168.0/512, pan, panning.Compatible)
		want := volume.Volume(3.0 / 4096)
		if original {
			want = 4.0 / 4096
		}

		if got := ramp.Target()[1]; got != want {
			t.Fatalf("original %t: right gain %g, want %g",
				original,
				got,
				want)
		}
	}
}

func TestStereoRamp(t *testing.T) {
	var ramp StereoRamp
	center, right := panning.CenterAhead, panning.MakeStereoPosition(1, 0, 1)
	ramp.Prepare(44100, 835, false, 1, 0.375, center, panning.Compatible)
	if ramp.at(0) != (StereoFrame{48.0 / 4096, 48.0 / 4096}) || ramp.at(15) != (StereoFrame{0.1875, 0.1875}) {
		t.Fatal("incorrect preamp or first increment")
	}

	ramp.Prepare(44100, 835, false, 1, 0.375, right, panning.Compatible)
	if ramp.length != 835 || ramp.start != [2]int{767 * rampUnit, 769 * rampUnit} || ramp.at(834) != (StereoFrame{-1.0 / 4096, 0.375}) || ramp.at(835) != (StereoFrame{0, 0.375}) {
		t.Fatal("incorrect smooth pan or endpoint correction", ramp)
	}

	ramp.Prepare(44100, 8, true, 1, 0.375, center, panning.Compatible)
	if ramp.length != 16 || ramp.target != (StereoFrame{0.09375, 0.28125}) {
		t.Fatal("interrupted pan did not retain its intermediate levels", ramp)
	}

	ramp.Prepare(44100, 835, true, 0.25, 0.375, center, panning.Compatible)
	if ramp.length != 42 || ramp.at(42) != (StereoFrame{0.046875, 0.046875}) {
		t.Fatal("incorrect fast volume drop", ramp)
	}
}

func TestStereoMatchesPanStages(t *testing.T) {
	pans := []panning.Position{
		panning.CenterAhead, panning.SurroundPosition,
		{Distance: 1}, {Angle: 0.72, Distance: 2.1}, {Distance: 0},
	}
	var bus StereoMixer
	var src testStream
	for _, width := range []float32{0, 0.25, 0.5, 0.9, 1, 1.5} {
		center := PanMixerStereo.GetMixingMatrix(panning.CenterAhead, 1)
		for _, pan := range pans {
			gains := PanMixerStereo.GetMixingMatrix(pan, 1).Apply(1)
			for _, ch := range []int{0, 1, 2, 4} {
				for _, x := range []volume.Volume{0, 0.125, -0.85, 1e-19, 1.1e-18, 2} {
					src.value = volume.Matrix{Channels: ch, StaticMatrix: volume.StaticMatrix{x, -0.25, 0.47, -1}}
					bus.Begin(1, width)
					bus.MixVoice(0, pan, &src, &src, sampling.Pos{}, 1)
					bus.ApplyMaster(1)
					input := center.ApplyToMatrix(src.value.Apply(1))
					pair := gains.ApplyToMatrix(input)
					left, right := pair.Get(0), pair.Get(1)
					if width != 1 {
						mid, side := (left+right)/2, (left-right)*volume.Volume(width)/2
						left, right = mid+side, mid-side
					}

					want := StereoFrame{left.ApplySingle(1), right.ApplySingle(1)}
					stem := Data{Data: MixBuffer{input}, PanMatrix: gains, Volume: 1}
					stem.SetOutputSeparation(width)
					var flat MixBuffer
					flat.Flatten(1, []ChannelData{{stem}})
					if bus.Frames[0] != want || (StereoFrame{flat[0].Get(0).ApplySingle(1), flat[0].Get(1).ApplySingle(1)}) != want {
						t.Fatalf("pan %v width %g ch %d x %g: got %v want %v",
							pan,
							width,
							ch,
							x,
							bus.Frames[0],
							want)
					}
				}
			}
		}
	}
}

func TestStereoCrossfeedAndMute(t *testing.T) {
	src := &testStream{value: volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, -0.5}}}
	routes := 0
	bus := StereoMixer{Route: func(slot int, preset StereoMatrix) StereoMatrix {
		routes++
		if slot == 1 {
			return StereoMatrix{}
		}

		return StereoMatrix{{0, -1}, {1, 0.5}}
	}}
	bus.Begin(8, 1)
	for slot := range 2 {
		got := bus.MixVoice(slot, panning.CenterAhead, src, src, sampling.Pos{}, 0.375)
		if got != (sampling.Pos{Pos: 3}) {
			t.Fatal(got)
		}
	}

	if src.calls != 16 || routes != 2 {
		t.Fatalf("filter calls %d, routes %d", src.calls, routes)
	}

	center := PanMixerStereo.GetMixingMatrix(panning.CenterAhead, 1).ApplyToMatrix(src.value)
	want := StereoFrame{-center.Get(1), center.Get(0) + 0.5*center.Get(1)}
	for _, f := range bus.Frames {
		if f != want {
			t.Fatalf("got %v want %v", f, want)
		}
	}

	bus.Begin(0, 1)
	bus.Begin(3, 1)
	for _, f := range bus.Frames {
		if f != (StereoFrame{}) {
			t.Fatal("stale audio after tick length changed")
		}
	}
}

func TestStereoPremixOffset(t *testing.T) {
	var m StereoMixer
	m.Begin(3, 1)
	flushes := 0
	d := Data{
		Data: MixBuffer{
			{
				Channels:     1,
				StaticMatrix: volume.StaticMatrix{2},
			},
		},
		Pos:    1,
		Volume: 0.5,
		PanMatrix: volume.Matrix{
			Channels:     2,
			StaticMatrix: volume.StaticMatrix{1, -1},
		},
		Flush: func() { flushes++ },
	}

	if err := m.AddPremix(d); err != nil {
		t.Fatal(err)
	}

	m.ApplyMaster(0.5)
	if flushes != 1 || m.Frames[1] != (StereoFrame{0.5, -0.5}) || m.Frames[0] != (StereoFrame{}) || m.Frames[2] != (StereoFrame{}) {
		t.Fatalf("flushes %d, frames %v", flushes, m.Frames)
	}

	d.Pos = 3
	if err := m.AddPremix(d); err == nil {
		t.Fatal("expected offset error")
	}
}

func BenchmarkStereoBus(b *testing.B) {
	for _, name := range []string{"Diagonal", "Crossfeed"} {
		b.Run(name, func(b *testing.B) {
			var m StereoMixer
			if name == "Crossfeed" {
				m.Route = func(_ int, _ StereoMatrix) StereoMatrix { return StereoMatrix{{0.9, 0.1}, {-0.2, 0.8}} }
			}

			src := &testStream{value: volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{0.2, -0.12}}}
			const frames, voices = 960, 32
			m.Begin(frames, 1)
			pcm := make([]byte, 0, frames*4)
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				m.Begin(frames, 1)
				for slot := range voices {
					m.MixVoice(slot, panning.CenterAhead, src, src, sampling.Pos{}, 1)
				}

				m.ApplyMaster(1.0 / voices)
				pcm = m.AppendPCM16LE(pcm[:0])
			}
		})
	}
}
