package mixing

import (
	"math"
	"testing"

	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/volume"
)

func almostEqual(a, b float64, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestIntegerOutputSeparation(t *testing.T) {
	width := newStereoWidth(0.5)
	width.integer = true
	left, right := width.apply(-13.5/MixScale, 6.75/MixScale)
	if left*MixScale != -7 || right*MixScale != 1 {
		t.Fatalf("truncated mid and side: %v, %v",
			left*MixScale,
			right*MixScale)
	}

	for _, base := range []int64{-16000, -4097, 4096, 16000} {
		boundary := base*4096 + 2048
		for _, delta := range []int64{-1, 0, 1} {
			want := int32(base)
			if delta >= 0 {
				want++
			}

			if got := mixerVolume(boundary + delta).ToIntSample(16); got != want {
				t.Fatalf("Q27 sample %d: got %d, want %d",
					boundary+delta,
					got,
					want)
			}
		}
	}
}

func TestTrackerPanProfiles(t *testing.T) {
	for _, position := range []int{0, 64, 128, 192, 256} {
		pan := panning.MakeStereoPosition(float32(position), 0, 256)
		linear := StereoFrame{volume.Volume(256-position) / 256, volume.Volume(position) / 256}
		soft := StereoFrame{min(0.5, linear[0]), min(0.5, linear[1])}
		for _, legacy := range []bool{false, true} {
			for _, profile := range []panning.MixProfile{panning.Compatible, panning.SoftBalance, panning.Original} {
				want := linear
				if profile == panning.SoftBalance || profile == panning.Original && legacy {
					want = soft
				}

				resolved := profile.Resolve(legacy)
				got := stereoLevels(pan, resolved)
				mono := WithMixProfile(PanMixerMono, resolved).GetMixingMatrix(pan, 1).Apply(1)
				if mono.Channels != 1 || mono.Get(0) != 0.5 {
					t.Fatal("mono not centered", position, resolved, mono)
				}

				if got != want {
					t.Fatal(position, profile, legacy, got, want)
				}
			}
		}
	}

	for position, want := range map[int]StereoFrame{
		0:   {1, 0},
		128: {46341.0 / 65536, 46341.0 / 65536},
		255: {4096.0 / 65536, 65408.0 / 65536},
		256: {4096.0 / 65536, 65408.0 / 65536},
	} {
		pan := panning.MakeStereoPosition(float32(position), 0, 256)
		if got := stereoLevels(pan, panning.CompatibleFT2); got != want {
			t.Fatal(position, got, want)
		}
	}
}

func TestPanBuffer(t *testing.T) {
	var buf PanBuffer
	input := volume.Matrix{
		Channels:     4,
		StaticMatrix: volume.StaticMatrix{1, -0.2, 0.5, 0.25},
	}

	for _, channels := range []int{1, 2, 4} {
		mixer := GetPanMixer(channels)
		for _, pan := range []panning.Position{
			panning.CenterAhead,
			panning.SurroundPosition,
			{Angle: 0.37, Distance: 1.25},
		} {
			for _, width := range []float32{0, 0.6, 1} {
				want := mixer.GetMixingMatrix(pan, width)
				got := buf.Set(mixer, pan, width)
				if got.Apply(0.7) != want.Apply(0.7) || got.ApplyToMatrix(input) != want.ApplyToMatrix(input) {
					t.Fatalf("pan mismatch: channels %d position %v width %g",
						channels,
						pan,
						width)
				}
			}
		}
	}
}

func TestPanMixerMonoMatrix(t *testing.T) {
	mixer := GetPanMixer(1)
	if mixer == nil {
		t.Fatalf("expected mono pan mixer")
	}
	if mixer.NumChannels() != 1 {
		t.Fatalf("expected mono mixer to report 1 channel, got %d", mixer.NumChannels())
	}
	pan := panning.Position{Angle: 0, Distance: 1}
	m := mixer.GetMixingMatrix(pan, 0)
	matrix := m.Apply(volume.Volume(1))
	if matrix.Channels != 1 || !almostEqual(float64(matrix.StaticMatrix[0]), 1.0, 1e-6) {
		t.Fatalf("unexpected mono matrix: %+v", matrix)
	}
}

func TestPanMixerStereoCenteredCoefficients(t *testing.T) {
	mixer := GetPanMixer(2)
	pan := panning.Position{Angle: 0, Distance: 1}
	pm := mixer.GetMixingMatrix(pan, 1)

	stereo, ok := pm.(panning.MixerStereo)
	if !ok {
		t.Fatalf("expected MixerStereo")
	}

	matrix := stereo.Apply(volume.Volume(1))
	if matrix.Channels != 2 {
		t.Fatalf("expected 2 channels, got %d", matrix.Channels)
	}
	if !almostEqual(float64(matrix.StaticMatrix[0]), 0, 1e-6) ||
		!almostEqual(float64(matrix.StaticMatrix[1]), 1, 1e-6) {
		t.Fatalf("unexpected coefficients: %+v", matrix.StaticMatrix)
	}
}

func TestStereoWidthPairs(t *testing.T) {
	for _, separation := range []float32{0, 0.5, 1, 1.5} {
		width := newStereoWidth(separation)
		for _, input := range []volume.StaticMatrix{
			{1, 1, 1, -1},
			{1, 0, 0, 1},
			{0.5, -0.5, -1, -1},
		} {
			got := width.applyMatrix(volume.Matrix{Channels: 4, StaticMatrix: input})
			for _, start := range []int{0, 2} {
				left, right := got.StaticMatrix[start], got.StaticMatrix[start+1]
				if got.Channels != 4 || left+right != input[start]+input[start+1] || left-right != (input[start]-input[start+1])*volume.Volume(separation) {
					t.Fatalf("width %g: %v -> %v",
						separation,
						input,
						got)
				}
			}
		}

		gains := PanMixerStereo.GetMixingMatrix(panning.SurroundPosition, separation).Apply(1).StaticMatrix
		if gains[0] != surroundScale*volume.Volume(separation) || gains[1] != -gains[0] {
			t.Fatalf("surround width %g: %v",
				separation,
				gains)
		}
	}
}

func TestPanMixerStereoApplyRespectsSeparation(t *testing.T) {
	mixer := GetPanMixer(2)
	pan := panning.Position{Angle: 0.2, Distance: 1}
	pm := mixer.GetMixingMatrix(pan, 0)

	stereo := pm.(panning.MixerStereo)

	matrix := stereo.Apply(volume.Volume(1))
	if matrix.Channels != 2 {
		t.Fatalf("expected 2 channels, got %d", matrix.Channels)
	}

	if !almostEqual(float64(matrix.StaticMatrix[0]), float64(matrix.StaticMatrix[1]), 1e-6) {
		t.Fatalf("expected separation=0 to collapse to mono, got L=%v R=%v", matrix.StaticMatrix[0], matrix.StaticMatrix[1])
	}
}

func TestPanMixerStereoSeparationZeroCollapsesToMono(t *testing.T) {
	mixer := GetPanMixer(2)
	pm := mixer.GetMixingMatrix(panning.Position{Angle: 0, Distance: 1}, 0)

	stereo := pm.(panning.MixerStereo)

	in := volume.Matrix{StaticMatrix: volume.StaticMatrix{1, -1}, Channels: 2}
	wet := stereo.StereoSeparationFunc(in)

	if wet.Channels != 2 {
		t.Fatalf("expected 2 channels after separation")
	}
	if !almostEqual(float64(wet.StaticMatrix[0]), 0, 1e-6) || !almostEqual(float64(wet.StaticMatrix[1]), 0, 1e-6) {
		t.Fatalf("expected collapse to mono zero: %+v", wet.StaticMatrix)
	}
}

func TestPanMixerStereoSeparationFullKeepsChannels(t *testing.T) {
	mixer := GetPanMixer(2)
	pm := mixer.GetMixingMatrix(panning.Position{Angle: 0, Distance: 1}, 1)

	stereo := pm.(panning.MixerStereo)

	in := volume.Matrix{StaticMatrix: volume.StaticMatrix{0.25, -0.25}, Channels: 2}
	wet := stereo.StereoSeparationFunc(in)

	if wet != in {
		t.Fatalf("expected stereo separation 1 to keep channels: got %+v want %+v", wet, in)
	}
}

func TestPanMixerQuadAngleZero(t *testing.T) {
	mixer := GetPanMixer(4)
	pan := panning.Position{Angle: 0, Distance: 1}
	pm := mixer.GetMixingMatrix(pan, 0)

	matrix := pm.Apply(volume.Volume(1))
	if matrix.Channels != 4 {
		t.Fatalf("expected 4-channel matrix, got %d", matrix.Channels)
	}
	expected := volume.StaticMatrix{0, 1, 0, 1}
	for i := 0; i < 4; i++ {
		if !almostEqual(float64(matrix.StaticMatrix[i]), float64(expected[i]), 1e-6) {
			t.Fatalf("channel %d mismatch: got %v want %v", i, matrix.StaticMatrix[i], expected[i])
		}
	}
}

func TestGetPanMixerUnknownChannels(t *testing.T) {
	if m := GetPanMixer(3); m != nil {
		t.Fatalf("expected nil mixer for unsupported channel count, got %#v", m)
	}
}
