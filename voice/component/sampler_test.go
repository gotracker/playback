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

	if got := voice.GetSample(sampling.Pos{Pos: 7, Frac: .5}); got.Get(0) <= 0 || got.Get(1) >= 0 || stream.Underruns() != 2 || voice.Underruns() != 2 {
		t.Fatalf("recovery across loop: %v (%d misses)",
			got,
			stream.Underruns())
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
				for _, mode := range []loop.Mode{loop.ModeDisabled, loop.ModeNormal, loop.ModeLegacy, loop.ModePingPong} {
					for _, step := range []float32{0, 0.185, 1, 1.123, 19.75} {
						checkBlockCursor(t, sample, mode, step, false)
						checkBlockCursor(t, sample, mode, step, true)
					}
				}
			}
		}
	}
}

func checkBlockCursor(t *testing.T, sample pcm.Sample, mode loop.Mode, step float32, cubic bool) {
	t.Helper()
	whole := loop.NewLoop(mode, loop.Settings{Begin: 2, End: 6})
	sampler := makePCMSampler(sample, whole, &loop.PingPong{Settings: loop.Settings{Begin: 1, End: 4}})
	sampler.settings.CubicInterpolation = cubic
	pos := sampling.Pos{Pos: 2, Frac: 0.75}
	var buf [4][257]volume.Volume
	for phase, size := range []int{7, 0, 129, 257, 128, 1} {
		switch phase {
		case 1:
			sampler.Release()
		case 3:
			sampler.Fadeout()
			pos = sampling.Pos{Pos: 6, Frac: 0.375}
		case 4:
			sampler.Attack()
			pos = sampling.Pos{}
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

		for idx := range size {
			frame := sampler.GetSample(pos)
			for channel := range sample.Channels() {
				got, want := buf[channel][idx], frame.Get(channel)
				if math.Float32bits(float32(got)) != math.Float32bits(float32(want)) {
					t.Fatalf("format %d mode %d phase %d step %g frame %d channel %d at %v: %v != %v",
						sample.Format(), mode, phase, step, idx, channel, pos, got, want)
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

func TestSamplerFadeoutPastEndWithoutLoop(t *testing.T) {
	data := []volume.Matrix{
		{StaticMatrix: volume.StaticMatrix{0.5}, Channels: 1},
		{StaticMatrix: volume.StaticMatrix{0.25}, Channels: 1},
	}
	samp := pcm.NewSampleNative(data, len(data), 1)

	var s Sampler[types.Period, testVolume, testVolume]
	s.Setup(SamplerSettings[types.Period, testVolume, testVolume]{
		Sample:        samp,
		DefaultVolume: testVolume(1),
		MixVolume:     testVolume(1),
	})

	got := s.GetSample(sampling.Pos{Pos: 3})
	want := volume.Matrix{StaticMatrix: volume.StaticMatrix{0.125}, Channels: 1}
	if got.Channels != want.Channels || !almostEqualVol(got.StaticMatrix[0], want.StaticMatrix[0], 1e-6) {
		t.Fatalf("unexpected fadeout result: got %+v want %+v", got, want)
	}
}
