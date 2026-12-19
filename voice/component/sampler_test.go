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

func makeMono(sample pcm.Sample, whole, sustain loop.Loop) *Sampler[types.Period, testVolume, testVolume] {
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

func TestMonoMatchesScalar(t *testing.T) {
	data := []byte{0, 128, 64, 255, 7, 83, 12, 24, 65, 243, 128, 0, 1, 127, 241, 199}
	for _, format := range []pcm.SampleDataFormat{
		pcm.SampleDataFormat8BitSigned,
		pcm.SampleDataFormat8BitUnsigned,
		pcm.SampleDataFormat16BitLESigned,
		pcm.SampleDataFormat16BitLEUnsigned,
	} {
		raw := pcm.NewSample(data, 8, 1, format)
		native, err := pcm.DecodeNative(raw)
		if err != nil {
			t.Fatal(err)
		}

		for _, sample := range []pcm.Sample{raw, native} {
			for _, mode := range []loop.Mode{loop.ModeDisabled, loop.ModeNormal, loop.ModeLegacy, loop.ModePingPong} {
				for _, step := range []float32{0, 0.185, 1, 1.123, 19.75} {
					checkMonoCursor(t, sample, mode, step)
				}
			}
		}
	}
}

func checkMonoCursor(t *testing.T, sample pcm.Sample, mode loop.Mode, step float32) {
	t.Helper()
	whole := loop.NewLoop(mode, loop.Settings{Begin: 2, End: 6})
	sampler := makeMono(sample, whole, &loop.PingPong{Settings: loop.Settings{Begin: 1, End: 4}})
	pos := sampling.Pos{Pos: 2, Frac: 0.75}
	var buf [257]volume.Volume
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

		if !sampler.SupportsMono() {
			t.Fatal("eligible sample declined")
		}

		before := sample.Tell()
		next := sampler.RenderMono(buf[:size], pos, step)
		if before != sample.Tell() {
			t.Fatal("shared sample cursor changed")
		}

		for idx, got := range buf[:size] {
			want := sampler.GetSample(pos).Get(0)
			if math.Float32bits(float32(got)) != math.Float32bits(float32(want)) {
				t.Fatalf("format %d mode %d phase %d step %g frame %d at %v: %v != %v",
					sample.Format(),
					mode,
					phase,
					step,
					idx,
					pos,
					got,
					want)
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

func TestUnsupportedMono(t *testing.T) {
	off := &loop.Disabled{}
	for _, src := range []pcm.Sample{
		nil,
		pcm.NewSample(nil, 1, 1, pcm.SampleDataFormat8BitSigned),
		pcm.NewSample([]byte{1, 2}, 1, 2, pcm.SampleDataFormat8BitSigned),
		pcm.NewSample([]byte{1, 2}, 1, 1, pcm.SampleDataFormat16BitBESigned),
		pcm.NewSampleNative([]volume.Matrix{{Channels: 1}}, 1, 1),
	} {
		if makeMono(src, off, off).SupportsMono() {
			t.Fatalf("accepted %T", src)
		}
	}

	short := pcm.NewSample([]byte{1}, 1, 1, pcm.SampleDataFormat8BitSigned)
	if makeMono(short, &loop.Normal{Settings: loop.Settings{End: 5}}, off).SupportsMono() {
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
