package component

import (
	"math"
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
