package component

import (
	"bytes"
	"context"
	"math"
	"sync"
	"testing"

	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
	"github.com/gotracker/playback/voice/loop"
	"github.com/gotracker/playback/voice/pcm"
	"github.com/gotracker/playback/voice/types"
)

type testVolume float32

func (testVolume) IsInvalid() bool                       { return false }
func (testVolume) IsUseInstrumentVol() bool              { return false }
func (v testVolume) ToVolume() volume.Volume             { return volume.Volume(v) }
func (testVolume) AddDelta(types.VolumeDelta) testVolume { return testVolume(0) }
func (testVolume) GetMax() testVolume                    { return testVolume(1) }

func almostEqualVol(a, b volume.Volume, tol float64) bool {
	return math.Abs(float64(a-b)) <= tol
}

func makePCMSampler(sample pcm.Sample, whole, sustain loop.Loop) *Sampler[types.Period, testVolume, testVolume] {
	var sampler Sampler[types.Period, testVolume, testVolume]
	sampler.Setup(SamplerSettings[types.Period, testVolume, testVolume]{
		Sample:        sample,
		MixVolume:     0.713,
		DefaultVolume: 1,
		WholeLoop:     whole,
		SustainLoop:   sustain,
	})
	sampler.Attack()
	return &sampler
}

type seekOnlySample struct{ pcm.Sample }

type privateSample struct {
	pcm.Sample
	readers int
}

func (s *privateSample) NewFrameReader() pcm.FrameReader {
	s.readers++
	return &privateReader{source: s.Sample.(pcm.FrameReader)}
}

type privateReader struct {
	source pcm.FrameReader
	last   int
}

func (r *privateReader) ReadFrame(index int) (volume.Matrix, error) {
	r.last = index
	return r.source.ReadFrame(index)
}

func TestSamplerSkipEligibility(t *testing.T) {
	raw := pcm.NewSample([]byte{10, 20}, 2, 1, pcm.SampleDataFormat8BitSigned)
	native, err := pcm.DecodeNative(raw)
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		sample pcm.Sample
		safe   bool
	}{
		{raw, true},
		{native, true},
		{seekOnlySample{raw}, false},
		{&privateSample{Sample: raw}, false},
	} {
		current := makePCMSampler(test.sample, nil, nil)
		past := current.Clone().(*Sampler[types.Period, testVolume, testVolume])
		if current.CanSkipSamples() != test.safe || past.CanSkipSamples() != test.safe {
			t.Fatalf("reader %T: expected skip eligibility %v on original and clone",
				current.reader,
				test.safe)
		}
	}
}

func TestSamplerCloneReaders(t *testing.T) {
	asset := pcm.NewSample([]byte{10, 20, 30, 40, 50}, 5, 1, pcm.SampleDataFormat8BitSigned)
	factory := &privateSample{Sample: asset}
	for _, sample := range []pcm.Sample{asset, seekOnlySample{asset}, factory} {
		asset.Seek(3)
		whole := &loop.Normal{Settings: loop.Settings{Begin: 1, End: 5}}
		sustain := &loop.Normal{Settings: loop.Settings{Begin: 1, End: 3}}
		voice := makePCMSampler(sample, whole, sustain)
		voice.SetPos(sampling.Pos{Pos: 3, Frac: .25})
		past := voice.Clone().(*Sampler[types.Period, testVolume, testVolume])
		if past.GetPos() != voice.GetPos() || past.settings.Sample != sample {
			t.Fatal("clone lost its playhead or copied the asset")
		}

		past.Release()
		past.SetPos(sampling.Pos{Pos: 4})
		if voice.GetSample(sampling.Pos{Pos: 3}) != past.GetSample(sampling.Pos{Pos: 1}) || voice.GetSample(sampling.Pos{Pos: 3}) == past.GetSample(sampling.Pos{Pos: 3}) {
			t.Fatal("releasing the past note changed the foreground sustain loop")
		}

		voice.Fadeout()
		voice.SetPos(sampling.Pos{})
		voice.Attack()
		if past.GetPos().Pos != 4 || past.keyOn || !voice.keyOn || asset.Tell() != 3 {
			t.Fatal("retrigger affected the past note or source cursor")
		}

		if sample == factory && (factory.readers != 2 || voice.reader == past.reader || voice.reader.(*privateReader).last != 1 || past.reader.(*privateReader).last != 3) {
			t.Fatal("factory did not supply independent readers")
		}
	}
}

func TestConcurrentSharedSamples(t *testing.T) {
	const length = 128
	data := make([]byte, length*2)
	for idx := range data {
		data[idx] = byte(idx * 31)
	}

	raw := pcm.NewSample(data, length, 2, pcm.SampleDataFormat8BitSigned)
	packed, err := pcm.DecodeNative(raw)
	if err != nil {
		t.Fatal(err)
	}

	stream, err := pcm.NewPCMStream(bytes.NewReader(data), length, 2, raw.Format(), pcm.StreamConfig{PageFrames: 32, Pages: 4})
	if err != nil {
		t.Fatal(err)
	}

	defer stream.Close()
	for page := range 4 {
		if err := stream.Prime(t.Context(), page*32); err != nil {
			t.Fatal(err)
		}
	}

	frames := make([]volume.Matrix, length)
	reader := pcm.NewFrameReader(raw)
	for idx := range frames {
		frames[idx], err = reader.ReadFrame(idx)
		if err != nil {
			t.Fatal(err)
		}
	}

	for _, sample := range []pcm.Sample{raw, packed, pcm.NewSampleNative(frames, length, 2), seekOnlySample{raw}, &privateSample{Sample: raw}, stream} {
		sample.Seek(7)
		voice := makePCMSampler(sample, nil, nil)
		voice.settings.CubicInterpolation = true
		start := make(chan struct{})
		var workers sync.WaitGroup
		for worker := range 6 {
			clone := voice.Clone().(*Sampler[types.Period, testVolume, testVolume])
			workers.Add(1)
			go func() {
				defer workers.Done()
				<-start
				for iteration := range 1024 {
					index := (iteration*17 + worker*11) % (length - 3)
					pos := sampling.Pos{Pos: index, Frac: .25}
					clone.SetPos(pos)
					if iteration%32 == 0 {
						clone.Release()
						clone.Attack()
					}

					got := clone.GetSample(clone.GetPos())
					for lane := range 2 {
						value := catmullRom(frames[max(0, index-1)].Get(lane), frames[index].Get(lane), frames[index+1].Get(lane), frames[index+2].Get(lane), pos.Frac)
						if got.Get(lane) != volume.Volume(.713).ApplySingle(value) {
							t.Errorf("%T worker %d frame %d lane %d: %v",
								sample,
								worker,
								index,
								lane,
								got)
							return
						}
					}
				}
			}()
		}

		close(start)
		workers.Wait()
		if sample.Tell() != 7 || voice.GetPos() != (sampling.Pos{}) {
			t.Fatalf("%T: concurrent playback changed the original playhead",
				sample)
		}
	}
}

func TestStreamInterpolationUnderrun(t *testing.T) {
	resume := make(chan struct{})
	stream, err := pcm.NewStream(8, 2, pcm.StreamConfig{PageFrames: 4}, func(ctx context.Context, first int, dst []volume.Matrix) error {
		if first != 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-resume:
			}
		}

		for idx := range dst {
			dst[idx] = volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{.25, -.125}}
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	defer stream.Close()
	if err := stream.Prime(t.Context(), 0); err != nil {
		t.Fatal(err)
	}

	voice := makePCMSampler(stream, &loop.Normal{Settings: loop.Settings{End: 8}}, nil)
	if voice.BlockChannels() != 0 {
		t.Fatal("stream must use indexed scalar reads")
	}

	nearest := sampling.Pos{Pos: 3, Frac: .5, NearestAtUnity: true}.WithIncrement(sampling.NewIncrement(1))
	if got := voice.GetSample(nearest); got != (volume.Matrix{Channels: 2}) {
		t.Fatalf("nearest underrun: %v",
			got)
	}

	for _, cubic := range []bool{false, true} {
		voice.settings.CubicInterpolation = cubic
		index := 3
		if cubic {
			index = 2
		}

		if got := voice.GetSample(sampling.Pos{Pos: index, Frac: .5}); got != (volume.Matrix{Channels: 2}) {
			t.Fatalf("partial frame on underrun: %v",
				got)
		}
	}

	close(resume)
	if err := stream.Prime(t.Context(), 4); err != nil {
		t.Fatal(err)
	}

	if got := voice.GetSample(sampling.Pos{Pos: 7, Frac: 0.5}); got.Get(0) <= 0 || got.Get(1) >= 0 || stream.Underruns() != 3 || voice.Underruns() != 3 {
		t.Fatalf("recovery across loop: %v (%d misses)",
			got,
			stream.Underruns())
	}
}

func TestDeferredKeyReentry(t *testing.T) {
	var key KeyModulator
	releases := 0
	key.Setup(KeyModulatorSettings{
		DeferredAttack:  key.Release,
		DeferredRelease: func() { releases++ },
	})

	for round := range 3 {
		key.Attack()
		key.DeferredUpdate()
		if releases != round {
			t.Fatal("processed a release in the same batch that queued it")
		}

		key.DeferredUpdate()
		if releases != round+1 {
			t.Fatal("lost a release queued during deferred attack")
		}
	}
}

func TestDeferredRetriggerClone(t *testing.T) {
	var foreground, background []bool
	settings := func(dst *[]bool) KeyModulatorSettings {
		return KeyModulatorSettings{
			DeferredAttack:  func() { *dst = append(*dst, true) },
			DeferredRelease: func() { *dst = append(*dst, false) },
		}
	}

	var key KeyModulator
	key.Setup(settings(&foreground))
	key.Attack()
	past := key.Clone(settings(&background))
	key.Release()
	past.Attack()
	key.DeferredUpdate()
	past.DeferredUpdate()
	if len(foreground) != 2 || !foreground[0] || foreground[1] || len(background) != 2 || !background[0] || !background[1] {
		t.Fatalf("foreground %v, past note %v",
			foreground,
			background)
	}
}

func TestScalarPreservesSampleCursor(t *testing.T) {
	frames := []volume.Matrix{
		{Channels: 2, StaticMatrix: volume.StaticMatrix{0.25, -0.5}},
		{Channels: 2, StaticMatrix: volume.StaticMatrix{-0.75, 0.125}},
	}

	native := pcm.NewSampleNative(frames, len(frames), 2)
	packed, err := pcm.DecodeNative(native)
	if err != nil {
		t.Fatal(err)
	}

	samples := []pcm.Sample{native, packed}
	for format := pcm.SampleDataFormat8BitUnsigned; format <= pcm.SampleDataFormat64BitBEFloat; format++ {
		native.Seek(0)
		sample, err := pcm.ConvertTo(native, format)
		if err != nil {
			t.Fatal(err)
		}

		samples = append(samples, sample)
	}

	for _, sample := range samples {
		sample.Seek(1)
		voice := makePCMSampler(sample, &loop.Disabled{}, &loop.Disabled{})
		voice.settings.CubicInterpolation = true
		got := voice.GetSample(sampling.Pos{Frac: 0.5})
		if got.Channels != 2 || got.Get(0) >= 0 || got.Get(1) >= 0 || sample.Tell() != 1 {
			t.Fatalf("%T format %v: frame %v, cursor %d",
				sample,
				sample.Format(),
				got,
				sample.Tell())
		}
	}
}

func TestSamplerIntegerLinear(t *testing.T) {
	raw := []byte{0, 127, 127, 0, 0, 127, 127, 0}
	current := makePCMSampler(pcm.NewSample(raw, 4, 2, pcm.SampleDataFormat8BitSigned), &loop.Normal{Settings: loop.Settings{End: 4}}, nil)
	current.unkeyed.mixVol = 1
	current.settings.IntegerLinear = true
	for _, frame := range []int{0, 3} {
		pos := sampling.Pos{Pos: frame}
		pos.SetPhase(0x7fffffff)
		want := [2]volume.Volume{16254.0 / 32768, 16258.0 / 32768}
		if frame == 3 {
			want[0], want[1] = want[1], want[0]
		}

		scalar := current.GetSample(pos)
		var left, right [1]volume.Volume
		current.RenderFixed(pos, sampling.NewIncrement(0.25), [4][]volume.Volume{left[:], right[:]})
		if scalar.Get(0) != want[0] || scalar.Get(1) != want[1] || left[0] != want[0] || right[0] != want[1] {
			t.Fatalf("frame %d: scalar %v, block %v/%v, want %v",
				frame,
				scalar,
				left,
				right,
				want)
		}
	}
}

func TestSamplerIntegerLinearHeadroom(t *testing.T) {
	frames := []volume.Matrix{
		{Channels: 1, StaticMatrix: volume.StaticMatrix{-3}},
		{Channels: 1, StaticMatrix: volume.StaticMatrix{3}},
	}

	sample, err := pcm.DecodeNative(pcm.NewSampleNative(frames, len(frames), 1))
	if err != nil {
		t.Fatal(err)
	}

	current := makePCMSampler(sample, &loop.Normal{Settings: loop.Settings{End: len(frames)}}, nil)
	current.unkeyed.mixVol = 1
	current.settings.IntegerLinear = true
	for frame, want := range []volume.Volume{1.5, -1.5} {
		pos := sampling.Pos{Pos: frame}
		pos.SetPhase(0xc0000000)
		scalar := current.GetSample(pos).Get(0)
		var block [1]volume.Volume
		current.RenderFixed(pos, sampling.NewIncrement(0.125), [4][]volume.Volume{block[:]})
		if scalar != want || block[0] != want {
			t.Errorf("frame %d: scalar %g, block %g, want %g",
				frame,
				scalar,
				block[0],
				want)
		}
	}
}

func TestUnityNearestPhase(t *testing.T) {
	raw := []byte{0, 16, 32, 64}
	current := makePCMSampler(pcm.NewSample(raw, 4, 1, pcm.SampleDataFormat8BitSigned), &loop.Normal{Settings: loop.Settings{End: 4}}, nil)
	current.unkeyed.mixVol = 1
	current.settings.IntegerLinear = true
	step := sampling.NewIncrement(1)
	for _, nearest := range []bool{true, false} {
		pos := sampling.Pos{Pos: 2, Frac: 0.5, NearestAtUnity: nearest}
		var dst [2]volume.Volume
		next := current.RenderFixed(pos, step, [4][]volume.Volume{dst[:]})
		want := [2]volume.Volume{0.375, 0.25}
		if nearest {
			want = [2]volume.Volume{0.5, 0}
		}

		if dst != want || current.GetSample(pos.WithIncrement(step)).Get(0) != want[0] || next.Phase() != 1<<31 {
			t.Fatalf("nearest %t: %v, cursor %+v, want %v",
				nearest,
				dst,
				next,
				want)
		}
	}
}

func TestFixedLoopPhase(t *testing.T) {
	raw := []byte{0, 0, 16, 32, 64, 96, 112, 0}
	active := &loop.Normal{Settings: loop.Settings{Begin: 2, End: 6}}
	current := makePCMSampler(pcm.NewSample(raw, len(raw), 1, pcm.SampleDataFormat8BitSigned), active, nil)
	current.unkeyed.mixVol = 1
	step := sampling.NewIncrement(44100.0 / 48000)
	const increment = (int64(44100) << 32) / 48000
	rawPos := 6<<32 - increment
	pos := sampling.Pos{Pos: 5}
	pos.SetPhase(uint32(rawPos))
	var lane [509]volume.Volume
	sizes := [...]int{1, 127, 509, 256, 3}
	remaining := 60 * 48000
	for block := 0; remaining > 0; block++ {
		size := min(remaining, sizes[block%len(sizes)])
		next := current.RenderFixed(pos, step, [4][]volume.Volume{lane[:size]})
		for idx, sample := range lane[:size] {
			if block == 1 && idx == 0 && sample != 0.125 {
				t.Fatalf("exact wrap hit %v instead of the loop start",
					sample)
			}

			if pos.Pos != int(rawPos>>32) || pos.Phase() != uint32(rawPos) || int(pos.Frac*1024) != int(uint32(rawPos)>>22) {
				t.Fatalf("block %d frame %d: %v, want %d:%08x",
					block,
					idx,
					pos,
					rawPos>>32,
					uint32(rawPos))
			}

			if idx == 0 || idx == size-1 {
				if want := current.GetSample(pos).Get(0); sample != want {
					t.Fatalf("block %d frame %d: %v, scalar %v",
						block,
						idx,
						sample,
						want)
				}
			}

			rawPos += increment
			pos.Advance(step)
		}

		if pos != next {
			t.Fatalf("block %d cursor %v vs %v",
				block,
				pos,
				next)
		}

		remaining -= size
	}
}

func TestLinearBlockPhase(t *testing.T) {
	const frames = 509
	step := sampling.NewIncrement(44100.0 / 48000)
	for _, channels := range []int{1, 2} {
		raw := make([]byte, channels*frames)
		for index := range raw {
			raw[index] = byte(37*index + index/7)
		}

		sample := pcm.NewSample(raw, frames, channels, pcm.SampleDataFormat8BitSigned)
		native, err := pcm.DecodeNative(sample)
		if err != nil {
			t.Fatal(err)
		}

		for _, source := range []pcm.Sample{sample, native} {
			whole := &loop.Normal{Settings: loop.Settings{Begin: 11, End: frames - 1}}
			current := makePCMSampler(source, whole, nil)
			pos := sampling.Pos{Pos: 3}
			pos.SetPhase(0xffffffa7)
			var data [2][257]volume.Volume
			for block, size := range []int{128, 257, 1, 256, 129, 127, 257, 4} {
				switch block {
				case 5:
					pos.SetReverse(true)
				case 7:
					pos = sampling.Pos{Pos: math.MaxInt - 1, Frac: 0.5}
				}

				dst := [4][]volume.Volume{data[0][:size], data[1][:size]}
				next := current.RenderFixed(pos, step, dst)
				for frame := range size {
					want := current.GetSample(pos)
					for channel := range channels {
						if got := dst[channel][frame]; math.Float32bits(float32(got)) != math.Float32bits(float32(want.Get(channel))) {
							t.Fatalf("%T block %d frame %d channel %d: got %v, want %v",
								source,
								block,
								frame,
								channel,
								got,
								want.Get(channel))
						}
					}

					pos.Advance(step)
				}

				if next != pos {
					t.Fatalf("%T block %d: cursor %v, want %v",
						source,
						block,
						next,
						pos)
				}
			}
		}
	}
}

func TestLoopLookahead(t *testing.T) {
	for _, span := range []int{4, 16, 17, 42} {
		raw := make([]byte, span+10)
		raw[3] = 96
		active := &loop.Normal{Settings: loop.Settings{Begin: 4, End: 4 + span}}
		current := makePCMSampler(pcm.NewSample(raw, len(raw), 1, pcm.SampleDataFormat8BitSigned), active, nil)
		current.settings.CubicInterpolation = true
		current.unkeyed.mixVol = 1
		pos := sampling.Pos{Pos: 4, Frac: 0.5}
		for _, count := range []int{1, 2, span - 3, 5, 1, 38} {
			block := make([]volume.Volume, count)
			next := current.RenderMono(block, pos, 1)
			for _, value := range block {
				var want volume.Volume
				if span > 16 && pos.Pos == 4 {
					want = -0.75 / 16
				}

				if scalar := current.GetSample(pos).Get(0); scalar != want || value != want {
					t.Fatalf("span %d at %v scalar %v block %v want %v",
						span,
						pos,
						scalar,
						value,
						want)
				}

				for delta := -3; delta <= 4; delta++ {
					frame := 4 + (pos.Pos-4+delta+span)%span
					if pos.Pos < 4+span-16 {
						frame = pos.Pos + delta
					}

					if got := loop.Tap(active, pos.Pos, delta, len(raw)); got != frame {
						t.Fatalf("span %d at %v delta %d got %d want %d",
							span,
							pos,
							delta,
							got,
							frame)
					}
				}

				pos.Add(1)
			}

			if next != pos {
				t.Fatalf("block cursor %v, want %v",
					next,
					pos)
			}
		}
	}
}

func TestOneFrameLoopLookahead(t *testing.T) {
	raw := []byte{0, 0, 16, 32, 64, 96}
	sample := pcm.NewSample(raw, len(raw), 1, pcm.SampleDataFormat8BitSigned)
	pos := sampling.Pos{Pos: 3, Frac: 0.5}
	want := catmullRom(0.125, 0.25, 0.5, 0.5, pos.Frac)
	for _, mode := range []loop.Mode{loop.ModeNormal, loop.ModePingPong, loop.ModeITPingPong} {
		active := loop.NewLoop(mode, loop.Settings{Begin: 4, End: 5})
		for index, frame := range []int{2, 3, 4, 4} {
			if got := loop.Tap(active, pos.Pos, index-1, len(raw)); got != frame {
				t.Errorf("mode %v tap %d: got frame %d, want %d",
					mode,
					index-1,
					got,
					frame)
			}
		}

		current := makePCMSampler(sample, active, nil)
		current.settings.CubicInterpolation = true
		current.unkeyed.mixVol = 1
		var block [1]volume.Volume
		current.RenderMono(block[:], pos, 1)
		if scalar := current.GetSample(pos).Get(0); scalar != want || block[0] != want {
			t.Errorf("mode %v scalar %v block %v, want %v",
				mode,
				scalar,
				block[0],
				want)
		}
	}
}

func TestAlignPortaLoop(t *testing.T) {
	sample := pcm.NewSample(make([]byte, 37), 37, 1, pcm.SampleDataFormat8BitSigned)
	current := makePCMSampler(sample, &loop.Normal{Settings: loop.Settings{Begin: 4, End: 37}}, nil)
	current.settings.IntegerLinear = true
	for _, frame := range []int{4, 36, 37, 38, 69, 70, 71} {
		pos := current.GetPos().WithIncrement(sampling.NewIncrement(0.5))
		pos.Pos = frame
		pos.SetPhase(0x32101234)
		current.SetPos(pos)
		current.AlignPortaLoop()
		want := frame
		if frame == 37 || frame == 70 {
			want = 4
		}

		if got := current.GetPos(); got.Phase() != pos.Phase() || got.Pos != want {
			t.Fatalf("portamento at %d: got %+v",
				frame,
				got)
		}
	}
}

func TestWrappedAttackForward(t *testing.T) {
	raw := make([]byte, 63)
	raw[len(raw)-1] = 96
	sample := pcm.NewSample(raw, len(raw), 1, pcm.SampleDataFormat8BitSigned)
	current := makePCMSampler(sample, &loop.Normal{Settings: loop.Settings{End: len(raw)}}, nil)
	current.settings.Resampler = sampling.OpenMPTResampler()
	current.unkeyed.mixVol = 1
	start := sampling.Pos{Frac: 0.25}
	wrapped := sampling.Pos{Pos: len(raw), Frac: 0.25}
	want := current.GetSample(wrapped).Get(0)
	if want == 0 || current.GetSample(start).Get(0) != 0 {
		t.Fatal("first-pass history must be distinct from the wrapped tail")
	}

	current.SetWrappedLoopStart(true)
	var block [18]volume.Volume
	end := current.RenderMono(block[:], start, 1)
	if block[0] != want || current.GetSample(start).Get(0) != want {
		t.Fatal("reattack lost the wrapped filter history")
	}

	current.SetPos(end)
	if current.GetSample(start).Get(0) != 0 {
		t.Fatal("wrapped attack survived leaving the lookahead window")
	}

	current.settings.IntegerLinear = true
	current.SetPos(wrapped)
	current.Release()
	current.Attack()
	current.SetPos(start)
	if current.GetSample(start).Get(0) != want {
		t.Fatal("same-instrument retrigger lost the wrapped filter history")
	}
}

func TestWrappedAttackPingPong(t *testing.T) {
	raw := make([]byte, 64)
	for frame := range raw {
		raw[frame] = byte(frame)
	}

	sample := pcm.NewSample(raw, len(raw), 1, pcm.SampleDataFormat8BitSigned)
	forward := makePCMSampler(sample, &loop.Normal{Settings: loop.Settings{Begin: 4, End: 52}}, nil)
	for _, frame := range []int{4, 51, 52, 67, 68, 104} {
		forward.SetPos(sampling.Pos{Pos: frame})
		if forward.WrappedLoopStart() != (frame == 52 || frame == 67 || frame == 104) {
			t.Fatalf("unexpected wrap at %d",
				frame)
		}
	}

	empty := makePCMSampler(nil, &loop.Normal{Settings: loop.Settings{End: 52}}, nil)
	if empty.WrappedLoopStart() {
		t.Fatal("missing sample carried a loop")
	}

	for _, frame := range []int{52, 53, 68, 69} {
		forward.SetPos(sampling.Pos{Pos: frame}.WithIncrement(sampling.NewIncrement(0.5)))
		if forward.WrappedLoopStart() != (frame == 53 || frame == 68) {
			t.Fatalf("unexpected last mixed frame at %d",
				frame)
		}
	}

	forward.SetPos(sampling.Pos{Pos: 53})

	for _, it := range []bool{false, true} {
		bounce := makePCMSampler(sample, &loop.PingPong{Settings: loop.Settings{End: len(raw)}, IT: it}, nil)
		bounce.unkeyed.mixVol = 1
		bounce.SetWrappedLoopStart(forward.WrappedLoopStart())
		var block [18]volume.Volume
		end := bounce.RenderMono(block[:], bounce.GetPos(), 1)
		for frame, got := range block {
			want := frame
			if frame < 16 {
				want = 63 - frame
				if it {
					want--
				}
			}

			if got != volume.Volume(want)/128 || bounce.GetSample(sampling.Pos{Pos: frame}).Get(0) != got {
				t.Fatalf("IT=%t frame=%d got=%g want=%d/128",
					it,
					frame,
					got,
					want)
			}
		}

		bounce.SetPos(end)
		if bounce.GetSample(sampling.Pos{}).Get(0) != 0 {
			t.Fatal("wrapped attack survived leaving the lookahead window")
		}
	}
}

func TestPingPongPadding(t *testing.T) {
	raw := []byte{0, 0, 0, 0, 96, 0, 0, 32, 64, 0, 0, 80, 48, 0, 0, 16}
	resident := pcm.NewSample(raw, 8, 2, pcm.SampleDataFormat8BitSigned)
	reader := pcm.NewFrameReader(resident)
	stream, err := pcm.NewStream(8, 2, pcm.StreamConfig{PageFrames: 4}, func(_ context.Context, first int, dst []volume.Matrix) error {
		for idx := range dst {
			value, err := reader.ReadFrame(first + idx)
			if err != nil {
				return err
			}
			dst[idx] = value
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	defer stream.Close()
	for _, page := range []int{0, 4} {
		if err := stream.Prime(t.Context(), page); err != nil {
			t.Fatal(err)
		}
	}

	for _, it := range []bool{false, true} {
		bounce := &loop.PingPong{Settings: loop.Settings{Begin: 2, End: 6}, IT: it}
		ordinary := &loop.Normal{Settings: loop.Settings{Begin: 3, End: 8}}
		high := []int{4, 5, 5, 4}
		lowFrame := 9
		beforeLow := []int{4, 3, 2, 2}
		atLow := []int{3, 2, 2, 3}
		if it {
			high = []int{4, 5, 4, 3}
			lowFrame = 8
			beforeLow = []int{4, 3, 2, 3}
			atLow = []int{3, 2, 3, 4}
		}

		for _, sample := range []pcm.Sample{resident, stream} {
			current := makePCMSampler(sample, ordinary, bounce)
			current.settings.CubicInterpolation = true
			current.unkeyed.mixVol = 1
			for _, test := range []struct {
				frame int
				taps  []int
				off   bool
			}{
				{2, []int{2, 2, 3, 4}, false},
				{5, high, false},
				{lowFrame - 1, beforeLow, false},
				{lowFrame, atLow, false},
				{5, []int{4, 5, 6, 7}, true},
				{7, []int{6, 7, 3, 4}, true},
			} {
				if test.off {
					current.Release()
				}

				const fraction = 0.25
				positions := []sampling.Pos{{Pos: test.frame, Frac: fraction}}
				if !test.off && test.frame >= bounce.End {
					current.SetPos(sampling.Pos{Pos: bounce.Begin})
					live := current.GetPos()
					live.Add(float32(test.frame-bounce.Begin) + fraction)
					positions = append(positions, live)
				}

				for _, pos := range positions {
					got := current.GetSample(pos)
					var lanes [2][1]volume.Volume
					if current.BlockChannels() == 2 {
						current.RenderStereo(lanes[0][:], lanes[1][:], pos, 0.5)
					}

					for lane := range 2 {
						at := func(idx int) volume.Volume { return volume.Volume(raw[2*test.taps[idx]+lane]) / 128 }
						want := catmullRom(at(0), at(1), at(2), at(3), fraction)
						if got.Get(lane) != want || current.BlockChannels() == 2 && lanes[lane][0] != want {
							t.Errorf("%T IT %t %v at %+v lane %d scalar %v block %v want %v",
								sample, it, test, pos, lane, got.Get(lane), lanes[lane][0], want)
						}
					}
				}
			}
		}
	}
}

func TestWrappedCubicCursor(t *testing.T) {
	raw := make([]byte, 21)
	for frame := range raw {
		raw[frame] = byte(37 * frame)
	}

	asset := pcm.NewSample(raw, len(raw), 1, pcm.SampleDataFormat8BitSigned)
	for _, mode := range []loop.Mode{loop.ModePingPong, loop.ModeITPingPong} {
		for _, span := range []int{2, 3, 4, 17} {
			active := loop.NewLoop(mode, loop.Settings{Begin: 2, End: 2 + span})
			current := makePCMSampler(asset, active, nil)
			current.settings.CubicInterpolation = true
			current.unkeyed.mixVol = 1
			elapsed := sampling.Pos{Pos: 2, Frac: 0.25}
			current.SetPos(elapsed)
			for _, count := range []int{1, 3, 7, 16, 41, 9} {
				live := current.GetPos()
				block := make([]volume.Volume, count)
				next := current.RenderMono(block, live, 1)
				for _, value := range block {
					want := current.GetSample(elapsed).Get(0)
					if got := current.GetSample(live).Get(0); got != want || value != want {
						t.Fatalf("mode %d span %d elapsed %v live %v: scalar %v block %v want %v",
							mode,
							span,
							elapsed,
							live,
							got,
							value,
							want)
					}

					live.Add(1)
					elapsed.Add(1)
				}

				if next != live {
					t.Fatalf("mode %d span %d: cursor %v, want %v",
						mode,
						span,
						next,
						live)
				}

				current.SetPos(next)
			}
		}
	}
}

func TestLivePingPongCursor(t *testing.T) {
	raw := []byte{0, 1, 2, 3, 4, 5, 6, 7}
	asset := pcm.NewSample(raw, len(raw), 1, pcm.SampleDataFormat8BitSigned)
	for _, test := range []struct {
		mode loop.Mode
		want []volume.Volume
	}{
		{loop.ModeITPingPong, []volume.Volume{2, 3.25, 4.5, 4.25, 3, 2.25, 3.5, 4.75, 4, 2.75, 2.5, 3.75}},
		{loop.ModePingPong, []volume.Volume{2, 3.25, 4.5, 5, 4, 2.75, 2, 2.75, 4, 5, 4.5, 3.25}},
	} {
		active := loop.NewLoop(test.mode, loop.Settings{Begin: 2, End: 6})
		for _, size := range []int{1, 3, 5, 12} {
			current := makePCMSampler(asset, nil, active)
			current.unkeyed.mixVol = 128
			current.SetPos(sampling.Pos{Pos: 2})
			for first := 0; first < len(test.want); first += size {
				pos := current.GetPos()
				block := make([]volume.Volume, min(size, len(test.want)-first))
				next := current.RenderMono(block, pos, 1.25)
				for idx, value := range block {
					want := test.want[first+idx]
					if scalar := current.GetSample(pos).Get(0); scalar != want || value != want {
						t.Fatalf("mode %d size %d frame %d got %v %v want %v",
							test.mode,
							size,
							first+idx,
							value,
							scalar,
							want)
					}

					pos.Add(1.25)
				}
				if next != pos {
					t.Fatalf("cursor %v, want %v",
						next,
						pos)
				}

				current.SetPos(next)
			}

			current.Release()
			start := current.GetPos()
			next := start
			next.Add(1)
			if next.Pos != start.Pos+1 || next.Frac != start.Frac {
				t.Fatalf("release kept sustain direction: %v to %v",
					start,
					next)
			}
		}
	}
}

func TestPingPongReleaseAtTurn(t *testing.T) {
	raw := []byte{0, 1, 2, 3, 4, 5, 6, 7}
	asset := pcm.NewSample(raw, len(raw), 1, pcm.SampleDataFormat8BitSigned)
	for _, test := range []struct {
		mode loop.Mode
		want sampling.Pos
	}{
		{loop.ModeITPingPong, sampling.Pos{Pos: 4, Frac: 0.25}},
		{loop.ModePingPong, sampling.Pos{Pos: 5}},
	} {
		sustain := loop.NewLoop(test.mode, loop.Settings{Begin: 2, End: 6})
		current := makePCMSampler(asset, nil, sustain)
		current.unkeyed.mixVol = 128
		current.SetPos(sampling.Pos{Pos: 2})
		pos := current.GetPos()
		for range 3 {
			pos.Add(1.25)
		}

		current.SetPos(pos)
		held := current.GetSample(pos)
		current.Release()
		released := current.GetPos()
		if got := current.GetSample(released); released != test.want || got != held {
			t.Errorf("mode %v: release at %v gave %v, want %v at %v",
				test.mode,
				released,
				got,
				held,
				test.want)
		}
	}
}

func TestITPingPongPlayback(t *testing.T) {
	data := []byte{0, 1, 2, 3, 4, 5, 6, 7}
	sample := pcm.NewSample(data, len(data), 1, pcm.SampleDataFormat8BitSigned)
	loopIT := loop.NewLoop(loop.ModeITPingPong, loop.Settings{Begin: 2, End: 6})
	for _, sustain := range []bool{false, true} {
		whole, held := loopIT, loop.Loop(&loop.Disabled{})
		if sustain {
			whole, held = held, whole
		}

		sampler := makePCMSampler(sample, whole, held)
		if !sampler.SupportsMono() {
			t.Fatal("IT ping-pong loop was not eligible for block rendering")
		}

		sampler.unkeyed.mixVol = 128
		want := []volume.Volume{4, 4.5, 5, 4.5, 4, 3.5, 3, 2.5, 2, 2.5, 3, 3.5, 4, 4.5, 5, 4.5, 4, 3.5, 3}
		got := make([]volume.Volume, len(want))
		pos := sampling.Pos{Pos: 4}
		next := sampler.RenderMono(got[:5], pos, 0.5)
		next = sampler.RenderMono(got[5:], next, 0.5)
		for frame, value := range want {
			if scalar := sampler.GetSample(pos).Get(0); scalar != value || got[frame] != value {
				t.Fatalf("sustain=%v at %v: scalar %v, block %v, want %v",
					sustain,
					pos,
					scalar,
					got[frame],
					value)
			}

			pos.Add(0.5)
		}

		sampler.SetPos(next)
		sampler.Release()
		sampler.RenderMono(got[:3], sampler.GetPos(), 0.5)
		if got[0] != 2.5 || sustain && (got[1] != 3 || got[2] != 3.5) || !sustain && (got[1] != 2 || got[2] != 2.5) {
			t.Fatalf("sustain=%v after release at %v: %v",
				sustain,
				sampler.GetPos(),
				got[:3])
		}
	}
}

func BenchmarkCubicBlock(b *testing.B) {
	benchmarkPCMBlock(b, sampling.Cubic)
}

func BenchmarkNearestBlock(b *testing.B) {
	benchmarkPCMBlock(b, sampling.Nearest)
}

func BenchmarkSincBlock(b *testing.B) {
	benchmarkPCMBlock(b, sampling.SINC8LP)
}

func benchmarkPCMBlock(b *testing.B, mode sampling.Mode) {
	for _, layout := range []struct {
		name     string
		channels int
	}{
		{"Mono", 1},
		{"Stereo", 2},
		{"Quad", 4},
	} {
		b.Run(layout.name, func(b *testing.B) {
			data := make([]byte, 256*layout.channels*2)
			for index := range data {
				data[index] = byte(71*index + index/5)
			}

			raw := pcm.NewSample(data, 256, layout.channels, pcm.SampleDataFormat16BitLESigned)
			current := makePCMSampler(raw, &loop.Normal{Settings: loop.Settings{Begin: 4, End: 252}}, nil)
			current.settings.Resampler = sampling.NewResampler(mode)
			current.settings.CubicInterpolation = mode == sampling.Cubic
			var samples [4][512]volume.Volume
			lanes := [4][]volume.Volume{samples[0][:], samples[1][:], samples[2][:], samples[3][:]}
			pos := sampling.Pos{Pos: 4, Frac: 0.5}
			step := sampling.NewIncrement(44100.0 / 48000)
			b.ReportAllocs()
			for b.Loop() {
				current.RenderFixed(pos, step, lanes)
			}
		})
	}
}

func TestPCMBlocksMatchScalar(t *testing.T) {
	data := make([]byte, 64)
	for idx := range data {
		data[idx] = byte(71*idx + idx/5)
	}

	for _, format := range []pcm.SampleDataFormat{
		pcm.SampleDataFormat8BitSigned,
		pcm.SampleDataFormat8BitUnsigned,
		pcm.SampleDataFormat16BitLESigned,
		pcm.SampleDataFormat16BitLEUnsigned,
	} {
		for _, channels := range []int{1, 2, 4} {
			raw := pcm.NewSample(data, 8, channels, format)
			native, err := pcm.DecodeNative(raw)
			if err != nil {
				t.Fatal(err)
			}

			for _, sample := range []pcm.Sample{raw, native} {
				for _, mode := range []loop.Mode{loop.ModeDisabled, loop.ModeNormal, loop.ModeLegacy, loop.ModePingPong, loop.ModeITPingPong} {
					for _, step := range []float32{0, 0.185, 1, 1.123, 1.25, 19.75} {
						for _, interpolation := range []sampling.Mode{sampling.Nearest, sampling.Linear, sampling.Cubic, sampling.SINC8LP, sampling.SINC8} {
							checkBlockCursor(t, sample, mode, step, interpolation)
						}
					}
				}
			}
		}
	}
}

func checkBlockCursor(t *testing.T, sample pcm.Sample, mode loop.Mode, step float32, interpolation sampling.Mode) {
	t.Helper()
	whole := loop.NewLoop(mode, loop.Settings{Begin: 2, End: 6})
	sampler := makePCMSampler(sample, whole, &loop.PingPong{Settings: loop.Settings{Begin: 1, End: 4}})
	sampler.settings.Resampler = sampling.NewResampler(interpolation)
	sampler.settings.CubicInterpolation = interpolation == sampling.Cubic
	pos := sampling.Pos{Pos: 2, Frac: 0.75}
	var buf [4][257]volume.Volume
	for phase, size := range []int{7, 0, 129, 257, 128, 1, 23, 13} {
		switch phase {
		case 1:
			sampler.Release()
		case 3:
			sampler.Fadeout()
			pos = sampling.Pos{Pos: 6, Frac: 0.375}
		case 4:
			sampler.Attack()
			pos = sampling.Pos{}
		case 6, 7:
			if interpolation != sampling.Nearest && interpolation < sampling.SINC8LP {
				continue
			}

			if phase == 7 {
				sampler.Fadeout()
			}

			pos = sampler.GetPos()
			pos.Pos = 3
			pos.SetPhase(0xabcdef01)
			pos.SetReverse(true)
		}

		if sampler.BlockChannels() != sample.Channels() || sampler.SupportsMono() != (sample.Channels() == 1) {
			t.Fatal("eligible sample declined")
		}

		before := sample.Tell()
		var next sampling.Pos
		switch sample.Channels() {
		case 1:
			next = sampler.RenderMono(buf[0][:size], pos, step)
		case 2:
			next = sampler.RenderStereo(buf[0][:size], buf[1][:size], pos, step)
		case 4:
			next = sampler.RenderQuad([4][]volume.Volume{buf[0][:size], buf[1][:size], buf[2][:size], buf[3][:size]}, pos, step)
		}
		if before != sample.Tell() {
			t.Fatal("shared sample cursor changed")
		}

		increment := sampling.NewIncrement(float64(step))
		for idx := range size {
			frame := sampler.GetSample(pos.WithIncrement(increment))
			for channel := range sample.Channels() {
				got, want := buf[channel][idx], frame.Get(channel)
				if math.Float32bits(float32(got)) != math.Float32bits(float32(want)) {
					t.Fatalf("format %d interpolation %d mode %d phase %d step %g frame %d channel %d at %v: %v != %v",
						sample.Format(),
						interpolation,
						mode,
						phase,
						step,
						idx,
						channel,
						pos,
						got,
						want)
				}
			}

			pos.Add(step)
		}

		if next != pos {
			t.Fatalf("cursor %v != %v",
				next,
				pos)
		}
	}
}

func TestSincBlockWindows(t *testing.T) {
	var data [64]byte
	for index := range data {
		data[index] = byte(71*index + index/5)
	}

	sample := pcm.NewSample(data[:], len(data), 1, pcm.SampleDataFormat8BitSigned)
	for _, mode := range []loop.Mode{loop.ModeDisabled, loop.ModeNormal, loop.ModeLegacy, loop.ModePingPong, loop.ModeITPingPong} {
		current := makePCMSampler(sample, loop.NewLoop(mode, loop.Settings{Begin: 9, End: 52}), nil)
		current.settings.Resampler = sampling.NewResampler(sampling.SINC8LP)
		pos := current.GetPos()
		pos.Pos = -1
		pos.SetPhase(0xabcdef01)
		step := sampling.NewIncrement(44100.0 / 48000)
		var block [257]volume.Volume
		next := current.RenderFixed(pos, step, [4][]volume.Volume{block[:]})
		for index, got := range block {
			want := current.GetSample(pos.WithIncrement(step)).Get(0)
			if got != want {
				t.Fatalf("mode %d frame %d at %v: %g != %g",
					mode,
					index,
					pos,
					got,
					want)
			}

			pos.Advance(step)
		}

		if next != pos {
			t.Fatalf("mode %d: cursor %+v, want %+v",
				mode,
				next,
				pos)
		}
	}
}

func TestCubicQuadTurns(t *testing.T) {
	data := make([]byte, 32)
	for index := range data {
		data[index] = byte(13*index + 3)
	}

	raw := pcm.NewSample(data, 8, 4, pcm.SampleDataFormat8BitSigned)
	for _, mode := range []loop.Mode{loop.ModePingPong, loop.ModeITPingPong} {
		current := makePCMSampler(raw, loop.NewLoop(mode, loop.Settings{Begin: 2, End: 7}), nil)
		current.settings.CubicInterpolation = true
		pos := current.GetPos()
		pos.Pos = 6
		pos.SetPhase(0xabcdef01)
		step := sampling.NewIncrement(44100.0 / 48000)
		var block [4][29]volume.Volume
		lanes := [4][]volume.Volume{block[0][:], block[1][:], block[2][:], block[3][:]}
		next := current.RenderFixed(pos, step, lanes)
		for index := range block[0] {
			want := current.GetSample(pos.WithIncrement(step))
			for channel, lane := range lanes {
				if lane[index] != want.Get(channel) {
					t.Fatalf("mode %d frame %d lane %d: %g != %g",
						mode,
						index,
						channel,
						lane[index],
						want.Get(channel))
				}
			}

			pos.Advance(step)
		}

		if next != pos {
			t.Fatalf("mode %d: cursor %+v, want %+v",
				mode,
				next,
				pos)
		}
	}
}

func TestCubicBeforeStart(t *testing.T) {
	sample := pcm.NewSample([]byte{64, 32}, 2, 1, pcm.SampleDataFormat8BitSigned)
	sampler := makePCMSampler(sample, &loop.Disabled{}, &loop.Disabled{})
	sampler.settings.CubicInterpolation = true
	pos := sampling.Pos{Pos: -1, Frac: .5}
	var dst [3]volume.Volume
	next := sampler.RenderMono(dst[:], pos, .5)
	for idx, value := range dst {
		if value != sampler.GetSample(pos).Get(0) {
			t.Fatalf("pre-roll mismatch at frame %d", idx)
		}
		pos.Add(.5)
	}
	if next != pos || dst[0] != 0 || dst[1] == 0 {
		t.Fatalf("pre-roll: %v, next %v", dst, next)
	}
}

func TestPaulaVoiceHistory(t *testing.T) {
	var source [128]byte
	for index := range source {
		source[index] = 64
	}

	settings := SamplerSettings[types.Period, testVolume, testVolume]{
		Sample:    pcm.NewSample(source[:], len(source), 1, pcm.SampleDataFormat8BitSigned),
		MixVolume: 1,
		Paula: &sampling.PaulaSettings{
			Rate:  44100,
			Model: sampling.PaulaA500,
		},
	}

	var first, second Sampler[types.Period, testVolume, testVolume]
	first.Setup(settings)
	second.Setup(settings)
	var pos sampling.Pos
	onset := first.GetSample(pos.WithIncrement(1 << 32))
	for index := range 40 {
		step := sampling.NewIncrement(0.6 + float64(index)/50)
		pos.Advance(step)
		first.SetPos(pos)
		value := first.GetSample(pos.WithIncrement(step))
		if index >= 30 && value.Get(0) != 0.5 {
			t.Fatalf("pitch slide restarted the step response at %d: %v",
				index,
				value)
		}
	}

	clone := first.Clone().(*Sampler[types.Period, testVolume, testVolume])
	first.Attack()
	start := sampling.Pos{}.WithIncrement(1 << 32)
	if onset.Get(0) == 0.5 || first.GetSample(start) != onset || second.GetSample(start) != onset || clone.GetSample(pos).Get(0) != 0.5 {
		t.Fatal("retrigger, second voice or clone shared Paula history")
	}
}

func TestInstrumentResampler(t *testing.T) {
	var current Sampler[types.Period, testVolume, testVolume]
	settings := SamplerSettings[types.Period, testVolume, testVolume]{
		Sample:             pcm.NewSample([]byte{64, 0, 0, 0}, 4, 1, pcm.SampleDataFormat8BitSigned),
		MixVolume:          1,
		CubicInterpolation: true,
		Resampler:          sampling.NewResampler(sampling.Linear),
		Paula: &sampling.PaulaSettings{
			Model: sampling.PaulaA500,
			Rate:  48000,
		},
		InstrumentResampler: sampling.NewResampler(sampling.Nearest),
	}

	var pos sampling.Pos
	pos.SetPhase(1 << 31)
	current.Setup(settings)
	background := current.Clone().(*Sampler[types.Period, testVolume, testVolume])
	settings.InstrumentResampler = nil
	current.Setup(settings)
	if current.paula == nil || background.paula != nil {
		t.Fatal("instrument override must supersede Paula only for the original note")
	}

	settings.Paula = nil
	current.Setup(settings)
	if current.GetSample(pos).Get(0) != 0.25 || background.GetSample(pos).Get(0) != 0.5 {
		t.Fatal("new note did not inherit linear or changed the background note")
	}

	settings.InstrumentResampler = sampling.NewResampler(sampling.Nearest)
	settings.Resampler = sampling.NewResamplerOverride(sampling.Linear)
	current.Setup(settings)
	if current.GetSample(pos).Get(0) != 0.25 || background.GetSample(pos).Get(0) != 0.5 {
		t.Fatal("explicit linear interpolation did not supersede the instrument for the new note")
	}
}

func TestResamplerModes(t *testing.T) {
	var source [32]byte
	source[10] = 64
	for mode := sampling.Nearest; mode <= sampling.SINC8; mode++ {
		var current Sampler[types.Period, testVolume, testVolume]
		current.Setup(SamplerSettings[types.Period, testVolume, testVolume]{Sample: pcm.NewSample(source[:], len(source), 1, pcm.SampleDataFormat8BitSigned), MixVolume: 1, CubicInterpolation: true, Resampler: sampling.NewResampler(mode)})
		clone := current.Clone().(*Sampler[types.Period, testVolume, testVolume])
		for _, phase := range []uint32{0, 1 << 31, 0xffffffff} {
			pos := sampling.Pos{Pos: 10}
			pos.SetPhase(phase)
			var block [4][]volume.Volume
			block[0] = make([]volume.Volume, 3)
			for _, step := range []sampling.Increment{1 << 32, 2 << 32, 1 << 32} {
				clone.RenderFixed(pos, step, block)
				got := current.GetSample(pos.WithIncrement(step)).Get(0)
				if got != block[0][0] {
					t.Fatal(mode, phase, step, got, block[0])
				}

				if phase == 0 && step == 2<<32 {
					want := [...]volume.Volume{0.5, 0.5, 0.5, 6963.0 / 32768, 15898.0 / 32768}
					if got != want[mode] {
						t.Fatalf("mode %d integer response %v",
							mode,
							float32(got))
					}
				}
			}
		}
	}
}

func TestCubicInterpolation(t *testing.T) {
	var wave [16]volume.Matrix
	for idx := range wave {
		wave[idx] = volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{volume.Volume(math.Sin(math.Pi * float64(idx) / 8))}}
	}
	settings := SamplerSettings[types.Period, testVolume, testVolume]{Sample: pcm.NewSampleNative(wave[:], len(wave), 1), MixVolume: 1}
	var linear, cubic Sampler[types.Period, testVolume, testVolume]
	linear.Setup(settings)
	settings.CubicInterpolation = true
	cubic.Setup(settings)
	var linearError, cubicError float64
	for frame := 1; frame < len(wave)-2; frame++ {
		pos := sampling.Pos{Pos: frame, Frac: .5}
		want := math.Sin(math.Pi * (float64(frame) + .5) / 8)
		linearError += math.Abs(float64(linear.GetSample(pos).Get(0)) - want)
		cubicError += math.Abs(float64(cubic.GetSample(pos).Get(0)) - want)
		if cubic.GetSample(sampling.Pos{Pos: frame}) != wave[frame] {
			t.Fatal("cubic changed an integer sample")
		}
	}
	if !(cubicError < linearError/10) {
		t.Fatalf("midpoint errors: cubic %g, linear %g", cubicError, linearError)
	}
}

func TestUnsupportedBlocks(t *testing.T) {
	off := &loop.Disabled{}
	for _, sample := range []pcm.Sample{
		pcm.NewSample(make([]byte, 3), 1, 3, pcm.SampleDataFormat8BitSigned),
		pcm.NewSample(make([]byte, 3), 1, 2, pcm.SampleDataFormat16BitLESigned),
		pcm.NewSample(make([]byte, 7), 1, 4, pcm.SampleDataFormat16BitLEUnsigned),
		pcm.NewSampleNative([]volume.Matrix{{Channels: 2}}, 1, 2),
	} {
		if makePCMSampler(sample, off, off).BlockChannels() != 0 {
			t.Fatalf("accepted unsupported %T with %d channels", sample, sample.Channels())
		}
	}
}

func TestUnsupportedMono(t *testing.T) {
	off := &loop.Disabled{}
	for _, src := range []pcm.Sample{
		nil,
		pcm.NewSample(nil, 1, 1, pcm.SampleDataFormat8BitSigned),
		pcm.NewSample([]byte{1, 2}, 1, 2, pcm.SampleDataFormat8BitSigned),
		pcm.NewSample([]byte{1, 2}, 1, 1, pcm.SampleDataFormat16BitBESigned),
		pcm.NewSampleNative([]volume.Matrix{{Channels: 1}}, 1, 1),
	} {
		if makePCMSampler(src, off, off).SupportsMono() {
			t.Fatalf("accepted %T", src)
		}
	}

	short := pcm.NewSample([]byte{1}, 1, 1, pcm.SampleDataFormat8BitSigned)
	if makePCMSampler(short, &loop.Normal{Settings: loop.Settings{End: 5}}, off).SupportsMono() {
		t.Fatal("accepted loop beyond the sample")
	}
}

func TestSamplerLerpsBetweenSamples(t *testing.T) {
	data := []volume.Matrix{
		{StaticMatrix: volume.StaticMatrix{1}, Channels: 1},
		{StaticMatrix: volume.StaticMatrix{0}, Channels: 1},
	}
	samp := pcm.NewSampleNative(data, len(data), 1)

	var s Sampler[types.Period, testVolume, testVolume]
	s.Setup(SamplerSettings[types.Period, testVolume, testVolume]{
		Sample:        samp,
		DefaultVolume: testVolume(1),
		MixVolume:     testVolume(1),
	})

	got := s.GetSample(sampling.Pos{Pos: 0, Frac: 0.5})
	want := volume.Matrix{StaticMatrix: volume.StaticMatrix{0.5}, Channels: 1}
	if got.Channels != want.Channels || !almostEqualVol(got.StaticMatrix[0], want.StaticMatrix[0], 1e-6) {
		t.Fatalf("unexpected lerp result: got %+v want %+v", got, want)
	}
}

func TestReverseLoopHistory(t *testing.T) {
	raw := make([]byte, 80)
	for frame := range raw {
		raw[frame] = byte(frame + 1)
	}

	sample := pcm.NewSample(raw, len(raw), 1, pcm.SampleDataFormat8BitSigned)
	bounds := loop.Settings{Begin: 20, End: 60}
	for _, active := range []loop.Loop{&loop.Normal{Settings: bounds}, &loop.PingPong{Settings: bounds, IT: true}} {
		current := makePCMSampler(sample, active, nil)
		current.settings.CubicInterpolation = true
		current.SetPos(sampling.Pos{Pos: 20, Frac: 0.5})
		first := current.GetPos()
		want := current.GetSample(first).Get(0)
		first.SetReverse(true)
		current.SetPos(first)
		if got := current.GetSample(current.GetPos()).Get(0); got != want {
			t.Errorf("%T reversal introduced loop history before the first turn: %g want %g",
				active,
				got,
				want)
		}

		current.SetPos(sampling.Pos{Pos: 1})
		intro := current.GetPos()
		intro.SetReverse(true)
		current.SetPos(intro)
		var tail [4]volume.Volume
		current.SetPos(current.RenderMono(tail[:], current.GetPos(), 1))
		if !current.SampleEnded() || tail[1] == 0 || tail[2] != 0 || tail[3] != 0 {
			t.Errorf("%T reversal jumped into loop from intro: %v",
				active,
				tail)
		}
	}
}

func TestReverseSustainRelease(t *testing.T) {
	raw := make([]byte, 80)
	for frame := range raw {
		raw[frame] = byte(frame + 1)
	}

	sample := pcm.NewSample(raw, len(raw), 1, pcm.SampleDataFormat8BitSigned)
	bounds := loop.Settings{Begin: 20, End: 60}
	current := makePCMSampler(sample, &loop.Normal{Settings: bounds}, &loop.Normal{Settings: bounds})
	current.settings.CubicInterpolation = true
	pos := sampling.Pos{Pos: 60, Frac: 0.5}
	pos.SetReverse(true)
	current.SetPos(pos)
	current.SetPos(current.GetPos())
	before := current.GetSample(current.GetPos()).Get(0)
	current.Release()
	after := current.GetPos()
	if got := current.GetSample(after).Get(0); got != before || !after.IsReverse() || after.Pos != 20 || after.Frac != 0.5 {
		t.Fatal("release changed identical reverse loop", before, got, after)
	}
}

func TestSamplerReverseLoop(t *testing.T) {
	raw := make([]byte, 80)
	for frame := range raw {
		raw[frame] = byte(1 + frame)
	}

	sample := pcm.NewSample(raw, len(raw), 1, pcm.SampleDataFormat8BitSigned)
	active := &loop.Normal{Settings: loop.Settings{Begin: 20, End: 60}}
	for _, mode := range []sampling.Mode{sampling.Cubic, sampling.SINC8LP, sampling.SINC8} {
		current := makePCMSampler(sample, active, nil)
		current.settings.Resampler = sampling.NewResampler(mode)
		current.settings.CubicInterpolation = mode == sampling.Cubic
		step := sampling.NewIncrement(0.5)
		pos := sampling.Pos{Pos: 60, Frac: 0.5}
		pos.SetReverse(true)
		current.SetPos(pos)
		live := current.GetPos()
		var frames [84]volume.Volume
		current.RenderMono(frames[:], live, 0.5)
		for frame, actual := range frames {
			wrapped := live
			wrapped.SetReverse(false)
			wrapped.Pos = live.Pos + active.Length()
			want := current.GetSample(wrapped.WithIncrement(step)).Get(0)
			if actual != want || current.GetSample(live.WithIncrement(step)).Get(0) != want {
				t.Error("reverse loop interpolation", mode, frame, actual, want)
				break
			}

			if frame == 80 {
				forward := live
				forward.SetReverse(false)
				if got := current.GetSample(forward.WithIncrement(step)).Get(0); got != want {
					t.Error("forward resume interpolation", mode, got, want)
				}
			}

			live.Advance(step)
		}
	}
}

func TestSamplerReverseEnd(t *testing.T) {
	sample := pcm.NewSample([]byte{10, 20, 42}, 3, 1, pcm.SampleDataFormat8BitSigned)
	current := makePCMSampler(sample, nil, nil)
	pos := sampling.Pos{}
	current.SetPos(pos)
	if current.SampleEnded() {
		t.Fatal("frame zero is still playable")
	}

	pos.Add(-0.25)
	current.SetPos(pos)
	if !current.SampleEnded() {
		t.Fatalf("reverse cursor %v is past the start of the sample",
			pos)
	}

	looped := makePCMSampler(sample, &loop.Normal{Settings: loop.Settings{End: 3}}, nil)
	looped.SetPos(pos)
	if looped.SampleEnded() {
		t.Fatal("reverse cursor ended a looping sample")
	}
}

func TestSamplerReverseFraction(t *testing.T) {
	sample := pcm.NewSample([]byte{10, 20, 42, 72, 96, 12}, 6, 1, pcm.SampleDataFormat8BitSigned)
	current := makePCMSampler(sample, nil, nil)
	for _, cubic := range []bool{false, true} {
		current.settings.CubicInterpolation = cubic
		pos := sampling.Pos{Pos: 4}
		for _, step := range []float32{-0.25, 0.25, -0.25, 0.25} {
			var dst [18]volume.Volume
			next := current.RenderMono(dst[:], pos, step)
			for idx, got := range dst {
				if idx == 1 && step < 0 && pos != (sampling.Pos{Pos: 3, Frac: 0.75}) {
					t.Fatal("wrong reverse phase", pos)
				}

				if want := current.GetSample(pos).Get(0); got != want || pos.Frac < 0 || pos.Frac >= 1 {
					t.Fatalf("step %v position %v got %v want %v",
						step,
						pos,
						got,
						want)
				}

				pos.Add(step)
			}

			if next != pos {
				t.Fatalf("block cursor %v scalar %v",
					next,
					pos)
			}
		}
	}
}

func TestSamplerEndpoint(t *testing.T) {
	flat := volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{0.5, -0.25}}
	stream, err := pcm.NewStream(5, 2, pcm.StreamConfig{PageFrames: 4}, func(_ context.Context, first int, dst []volume.Matrix) error {
		for idx := range dst {
			dst[idx] = flat
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	defer stream.Close()
	for _, page := range []int{0, 4} {
		if err := stream.Prime(t.Context(), page); err != nil {
			t.Fatal(err)
		}
	}

	for _, sample := range []pcm.Sample{
		pcm.NewSample([]byte{64, 224}, 1, 2, pcm.SampleDataFormat8BitSigned),
		pcm.NewSample([]byte{64, 224, 64, 224}, 2, 2, pcm.SampleDataFormat8BitSigned),
		stream,
	} {
		current := makePCMSampler(sample, nil, nil)
		for _, cubic := range []bool{false, true} {
			current.settings.CubicInterpolation = cubic
			pos := sampling.Pos{Pos: sample.Length() - 1, Frac: 0.5}
			var left, right [4]volume.Volume
			if current.BlockChannels() == 2 {
				current.RenderStereo(left[:], right[:], pos, 0.5)
			}

			for frame := range left {
				want := volume.Matrix{Channels: 2}
				if frame == 0 {
					want = flat.Apply(0.713)
				}

				if got := current.GetSample(pos); got != want || current.BlockChannels() == 2 && (left[frame] != want.Get(0) || right[frame] != want.Get(1)) {
					t.Fatalf("%T length=%d cubic=%t pos=%v got %v block=%v/%v want %v",
						sample,
						sample.Length(),
						cubic,
						pos,
						got,
						left,
						right,
						want)
				}

				pos.Add(0.5)
			}
		}
	}
}
