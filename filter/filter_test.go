package filter

import (
	"math"
	"math/cmplx"
	"testing"

	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing/volume"
)

func TestEchoPanThreshold(t *testing.T) {
	for _, pan := range []float32{0.49999997, 0.5, 0.50000006} {
		echo := EchoFilter{EchoFilterSettings: EchoFilterSettings{WetDryMix: 1, PanDelay: pan}}
		echo.SetPlaybackRate(48000)
		echo.Filter(volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, 0}})
		for frame := 1; frame < 48; frame++ {
			echo.Filter(volume.Matrix{Channels: 2})
		}

		want := volume.StaticMatrix{1, 0}
		if pan >= 0.5 {
			want = volume.StaticMatrix{0, 1}
		}

		if got := echo.Filter(volume.Matrix{Channels: 2}); got.StaticMatrix != want {
			t.Fatalf("pan %g: got %v, want %v",
				pan,
				got.StaticMatrix,
				want)
		}
	}
}

func almostEqualVol(a, b volume.Volume, tol float64) bool {
	return math.Abs(float64(a-b)) <= tol
}

// helper to compare two matrices of equal channel counts within tolerance
func assertMatrixAlmostEqual(t *testing.T, got, want volume.Matrix, tol float64) {
	t.Helper()
	if got.Channels != want.Channels {
		t.Fatalf("channel mismatch: got %d want %d",
			got.Channels,
			want.Channels)
	}

	for i := 0; i < got.Channels; i++ {
		if !almostEqualVol(got.StaticMatrix[i], want.StaticMatrix[i], tol) {
			t.Fatalf("channel %d mismatch: got %v want %v", i, got.StaticMatrix[i], want.StaticMatrix[i])
		}
	}
}

func TestAmigaLPFFilterProgression(t *testing.T) {
	for _, rate := range []float64{44100, 48000, 3546895} {
		stage := NewAmigaLPF(frequency.Frequency(rate))
		for _, enabled := range []bool{false, true, false} {
			stage.SetLED(enabled)
			impulse := make([]volume.Volume, int(rate/100))
			impulse[0] = 1
			stage.ProcessMono(impulse)
			if !enabled && (impulse[0] != 1 || impulse[1] != 0) {
				t.Fatalf("bypass changed impulse: %v",
					impulse[:3])
			}

			for _, hz := range []float64{
				0,
				500,
				3275,
				8000,
				16000,
			} {
				var response complex128
				for frame, value := range impulse {
					response += cmplx.Rect(float64(value), -2*math.Pi*hz*float64(frame)/rate)
				}

				want := complex(1.0, 0)
				if enabled {
					ratio := math.Tan(math.Pi*hz/rate) / math.Tan(math.Pi*3275/rate)
					want /= complex(1-ratio*ratio, math.Sqrt2*math.Pow(10, 0.035)*ratio)
				}

				if cmplx.Abs(response-want) > 1e-6 {
					t.Fatalf("%v Hz at %v LED %t got %v want %v",
						hz,
						rate,
						enabled,
						response,
						want)
				}
			}
		}
	}
}

func TestAmigaResponseSelection(t *testing.T) {
	for _, rate := range []frequency.Frequency{
		44100,
		48000,
		3546895,
	} {
		for model, cutoff := range map[AmigaResponse]float64{
			AmigaA500:       4900,
			AmigaA1200:      32000,
			AmigaUnfiltered: 0,
		} {
			stage := NewAmigaResponse(rate, model, false)
			var fixed float64
			for _, on := range []bool{false, true, false} {
				stage.SetLED(on)
				got := make([]volume.Volume, 512)
				got[0], got[len(got)-1] = 1, -0.5
				want := make([]volume.Volume, len(got))
				for idx, input := range got {
					if cutoff == 0 {
						want[idx] = input
					} else {
						angular := 2 * math.Pi * cutoff / float64(rate)
						fixed = (angular*float64(input) + fixed) / (1 + angular)
						want[idx] = volume.Volume(fixed)
					}
				}

				if on && cutoff > 0 {
					NewAmigaLPF(rate).ProcessMono(want)
				}

				stage.ProcessMono(got[:3])
				stage.SetLED(on)
				stage.ProcessMono(got[3:])
				for idx, value := range got {
					if !almostEqualVol(value, want[idx], 1e-6) {
						t.Fatalf("model %d rate %v LED %t frame %d got %v want %v",
							model,
							rate,
							on,
							idx,
							value,
							want[idx])
					}
				}
			}
		}
	}
}

func TestEchoFilterZeroDelayNoFeedback(t *testing.T) {
	echo := EchoFilter{
		EchoFilterSettings: EchoFilterSettings{
			WetDryMix:  0.5,
			Feedback:   0,
			LeftDelay:  0.125, // yields 1-sample delay at 4Hz playback rate
			RightDelay: 0.125,
			PanDelay:   0,
		},
	}
	echo.SetPlaybackRate(frequency.Frequency(4))

	dry := volume.Matrix{StaticMatrix: volume.StaticMatrix{1, -1}, Channels: 2}

	first := echo.Filter(dry)
	expectedFirst := dry.Apply(volume.Volume(0.5))
	assertMatrixAlmostEqual(t, first, expectedFirst, 1e-6)

	second := echo.Filter(dry)
	assertMatrixAlmostEqual(t, second, dry, 1e-6)
}

func TestEchoDelays(t *testing.T) {
	for _, test := range []struct {
		left, right, pan float32
		frames           [2]int
	}{
		{-1, 2, 0.5, [2]int{48, 96000}},
		{0.25, 0.75, 0.5, [2]int{24036, 72012}},
		{1, 0, 0, [2]int{96000, 48}},
		{1, 0, 0.5, [2]int{0, 48}},
		{1, 1, 1, [2]int{0, 96000}},
	} {
		stage := EchoFilter{EchoFilterSettings: EchoFilterSettings{WetDryMix: 2, Feedback: -1, LeftDelay: test.left, RightDelay: test.right, PanDelay: test.pan}}
		stage.SetPlaybackRate(48000)
		for frame := range 96002 {
			dry := volume.Matrix{Channels: 2}
			if frame == 0 {
				dry.StaticMatrix = volume.StaticMatrix{1, -1}
			}

			got := stage.Filter(dry)
			if frame == 0 && stage.PendingFrames() != max(test.frames[0], test.frames[1]) {
				t.Fatalf("delays %v: pending %d",
					test.frames,
					stage.PendingFrames())
			}

			for source, delay := range test.frames {
				channel := source
				if test.pan >= 0.5 {
					channel = 1 - source
				}

				var want volume.Volume
				if frame == delay {
					want = volume.Volume(1 - 2*source)
				}

				if got.StaticMatrix[channel] != want {
					t.Fatalf("delays %v frame %d channel %d got %v want %v",
						test.frames,
						frame,
						channel,
						got,
						want)
				}
			}
		}
	}

	stage := EchoFilter{EchoFilterSettings: EchoFilterSettings{Feedback: 2, WetDryMix: -1, PanDelay: float32(math.NaN())}}
	stage.SetPlaybackRate(48000)
	if stage.Feedback != 1 || stage.initialFeedback != 0 || stage.WetDryMix != 0 || stage.PanDelay != 0 {
		t.Fatal("invalid normalized controls", stage.EchoFilterSettings)
	}
}

func TestEchoStereoHistory(t *testing.T) {
	for _, pan := range []float32{0, 1} {
		stage := EchoFilter{EchoFilterSettings: EchoFilterSettings{
			WetDryMix: 0.75, Feedback: 0.6, PanDelay: pan, LeftDelay: 1, RightDelay: 0.25,
		}}
		stage.SetPlaybackRate(64)
		ref := stage.Clone().(*EchoFilter)
		for frame := range 1024 {
			var pair [2]volume.Volume
			if frame < 256 {
				pair = [2]volume.Volume{volume.Volume(frame%11-5) / 8, volume.Volume(frame%17-8) / 16}
			}

			want := ref.Filter(volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{pair[0], pair[1]}})
			got := stage.FilterStereo(pair)
			if got[0] != want.Get(0) || got[1] != want.Get(1) || stage.PendingFrames() != ref.PendingFrames() {
				t.Fatalf("pan %g frame %d: got %v, want %v",
					pan,
					frame,
					got,
					want)
			}
		}
	}
}

func TestEchoHistory(t *testing.T) {
	stage := EchoFilter{EchoFilterSettings: EchoFilterSettings{WetDryMix: 1, Feedback: 0.6, PanDelay: 1}}
	stage.SetPlaybackRate(48000)
	stage.Filter(volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1}})
	if stage.PendingFrames() != 48 {
		t.Fatalf("pending frames %d",
			stage.PendingFrames())
	}

	clone := stage.Clone()
	clone.SetPlaybackRate(48000)
	silence := volume.Matrix{Channels: 2}
	for frame := 1; frame <= 144; frame++ {
		got := stage.Filter(silence)
		if other := clone.Filter(silence); got != other {
			t.Fatalf("clone diverged at frame %d: %v vs %v",
				frame,
				got,
				other)
		}

		want := silence
		if frame%48 == 0 {
			want.StaticMatrix[(frame/48)%2] = volume.Volume(0.8 * math.Pow(0.6, float64(frame/48-1)))
		}

		assertMatrixAlmostEqual(t, got, want, 1e-6)
	}

	stage.ResetHistory()
	if stage.PendingFrames() != 0 || clone.(*EchoFilter).PendingFrames() != 48 {
		t.Fatal("reset changed pending clone feedback")
	}

	for frame := range 48 {
		if stage.Filter(silence) != silence {
			t.Fatal("echo survived reset")
		}

		if clone.Filter(silence) == silence && frame == 47 {
			t.Fatal("clone shared delay memory")
		}
	}
}

func TestResonantFilterBypassWhenWideOpen(t *testing.T) {
	rf := NewITResonantFilter(0xFF, 0x00, false, false)
	rf.SetPlaybackRate(frequency.Frequency(44100))

	dry := volume.Matrix{StaticMatrix: volume.StaticMatrix{0.25, -0.25}, Channels: 2}

	wet := rf.Filter(dry)
	if wet != dry {
		t.Fatalf("expected bypass output to equal input: got %v want %v",
			wet,
			dry)
	}

	if rf.(*ResonantFilter).enabled {
		t.Fatal("filter should be disabled for wide-open cutoff and zero resonance")
	}
}

func TestITFilterResponse(t *testing.T) {
	for _, extended := range []bool{false, true} {
		for _, highpass := range []bool{false, true} {
			for _, base := range []byte{48, 120, 127} {
				cutoff := base | 128
				if base == 127 {
					cutoff = 0
				}

				stage := NewITResonantFilter(cutoff, 0x80|32, extended, highpass).(*ResonantFilter)
				for _, env := range []byte{0, 32, 64, 32} {
					stage.UpdateEnv(env)
					for _, rate := range []frequency.Frequency{8000, 44100, 96000} {
						stage.SetPlaybackRate(rate)
						stage.ResetHistory()
						span := 24.0
						if extended {
							span = 20
						}

						hz := min(float64(rate)/2, 110*math.Pow(2, 0.25+float64(base)*float64(env)/(64*span)))
						ratio := float64(rate) / (2 * math.Pi * hz)
						damping := math.Pow(10, -32.0*24/2560)
						loss := damping*(ratio+1) - 1
						if extended {
							loss = 2*damping*ratio - min(1-2*damping, 2*ratio)
						}

						gain := 1 / (1 + loss + ratio*ratio)
						var last, prev float64
						for frame := range 12 {
							input := 0.0
							if frame == 0 {
								input = 1
							}

							low := (input + (loss+2*ratio*ratio)*last - ratio*ratio*prev) * gain
							prev, last = last, low
							want := low
							if highpass {
								want = input - low
							}

							got := stage.Filter(volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{volume.Volume(input)}})
							if !almostEqualVol(got.StaticMatrix[0], volume.Volume(want), 1e-5) {
								t.Fatalf("extended=%t highpass=%t cutoff=%d env=%d rate=%v frame=%d got %v want %v",
									extended,
									highpass,
									base,
									env,
									rate,
									frame,
									got.StaticMatrix[0],
									want)
							}
						}
					}
				}
			}
		}
	}
}

func TestITFilterDeferredMode(t *testing.T) {
	stage := NewITResonantFilter(0xa0, 0, false, false).(*ResonantFilter)
	stage.SetPlaybackRate(48000)
	impulse := volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{1}}
	stage.Filter(impulse)
	control := stage.Clone()
	stage.ApplyControls(ITResonantFilterParams{Cutoff: 0xff})
	stage.SetHighpass(true)
	for _, input := range []volume.Matrix{impulse, {Channels: 1}, {Channels: 1}} {
		if stage.Filter(input) != control.Filter(input) {
			t.Fatal("full cutoff changed the active feedback mode mid-note")
		}
	}

	stage.ApplyControls(ITResonantFilterParams{Cutoff: 0xa0})
	stage.ResetHistory()
	if got := stage.Filter(impulse).StaticMatrix[0]; got < 0.99 {
		t.Fatalf("pending high-pass mode not applied: %v",
			got)
	}
}

func TestITFilterTrigger(t *testing.T) {
	stage := NewITResonantFilter(0, 0, false, false).(*ResonantFilter)
	stage.SetPlaybackRate(48000)
	stage.UpdateEnv(32)
	impulse := volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{1}}
	first := stage.Filter(impulse)
	control := stage.Clone()
	stage.UpdateEnv(64)
	silence := volume.Matrix{Channels: 1}
	if got := stage.Filter(silence); got != control.Filter(silence) || got.StaticMatrix[0] == 0 {
		t.Fatalf("mid-note maximum lost ringing: %v",
			got)
	}

	stage.UpdateEnv(16)
	if stage.Filter(silence).StaticMatrix[0] == 0 {
		t.Fatal("cutoff change reset history")
	}

	stage.SetEnvelopeModifier(256, true)
	if stage.Filter(impulse) != impulse || stage.enabled {
		t.Fatal("trigger did not bypass filter")
	}

	stage.UpdateEnv(32)
	if got := stage.Filter(impulse); got != first || got == impulse {
		t.Fatalf("reactivated filter: %v want %v",
			got,
			first)
	}
}

func TestITIntegerFilterCoefficientTie(t *testing.T) {
	stage := NewITResonantFilter(221, 0xa0, false, false).(*ResonantFilter)
	stage.UseIntegerMixer()
	stage.SetPlaybackRate(44100)
	if stage.a0*(1<<24) != 1068124.5 || stage.coefficients[0] != 1068125 {
		t.Fatalf("feed coefficient %g rounded to %d",
			stage.a0*(1<<24),
			stage.coefficients[0])
	}
}

func TestITIntegerFilterHistory(t *testing.T) {
	const unit = 1 << 15
	for _, highpass := range []bool{false, true} {
		stage := NewITResonantFilter(0xc0, 0xa0, false, highpass).(*ResonantFilter)
		stage.UseIntegerMixer()
		stage.SetPlaybackRate(44100)
		if stage.coefficients[0] != int32(math.Round(float64(stage.a0)*(1<<24))) || stage.coefficients[0] == 0 {
			t.Fatal("incorrect fixed-point feed coefficient")
		}

		stage.coefficients = [3]int32{1 << 23, 1 << 23, -1 << 22}
		block := stage.Clone().(*ResonantFilter)
		input := []volume.Volume{3.0 / unit, -3.0 / unit, 0}
		want := []volume.Volume{1.0 / unit, 0, 0}
		if highpass {
			want[1] = -2.0 / unit
		}

		for idx, value := range input {
			got := stage.Filter(volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{value, -value}})
			if got.Get(0) != want[idx] || got.Get(1) != -want[idx] {
				t.Fatalf("highpass=%t frame %d: %v",
					highpass,
					idx,
					got)
			}
		}

		block.ProcessMono(input[:1])
		block.ProcessMono(input[1:])
		if block.channels[0] != stage.channels[0] || input[0] != want[0] || input[1] != want[1] || input[2] != want[2] {
			t.Fatal("split block lost the fractional feedback history")
		}

		block.ResetHistory()
		if block.channels[0] != (itResonantFilterChannelData{}) {
			t.Fatal("reset retained fixed-point history")
		}
	}
}

func TestITFilterHistory(t *testing.T) {
	for _, highpass := range []bool{false, true} {
		stage := NewITResonantFilter(0x80|96, 0x80|100, false, highpass).(*ResonantFilter)
		stage.SetPlaybackRate(48000)
		stage.channels[0] = itResonantFilterChannelData{ynz1: 3, ynz2: -4}
		stage.channels[1] = itResonantFilterChannelData{ynz1: -5, ynz2: 6}
		limited := stage.Filter(volume.Matrix{Channels: 2})
		wantLimited := 2*stage.b0 - 2*stage.b1
		if limited.StaticMatrix[0] != wantLimited || limited.StaticMatrix[1] != -wantLimited {
			t.Fatalf("unbounded feedback operands: %v",
				limited)
		}

		stage.ResetHistory()
		var last, prev [2]volume.Volume
		var peak volume.Volume
		for frame := range 1024 {
			in := volume.Matrix{Channels: 2}
			if frame < 48 {
				input := volume.Volume(math.Sin(2 * math.Pi * 2093 * float64(frame) / 48000))
				in.StaticMatrix = volume.StaticMatrix{input, -input / 4}
			}

			out := stage.Filter(in)
			for channel := range 2 {
				input := in.StaticMatrix[channel]
				want := input*stage.a0 + min(max(last[channel], -2), 2)*stage.b0 + min(max(prev[channel], -2), 2)*stage.b1
				prev[channel], last[channel] = last[channel], want
				if highpass {
					last[channel] -= input
				}

				peak = max(peak, want, -want)
				if out.StaticMatrix[channel] != want || frame == 1023 && math.Abs(float64(want)) > 1e-4 {
					t.Fatalf("highpass=%t channel=%d frame=%d output=%v want %v",
						highpass,
						channel,
						frame,
						out,
						want)
				}
			}
		}

		if peak <= 1 {
			t.Fatalf("no resonant peak: %v",
				peak)
		}
	}
}

func TestResonantFilterAppliesCoefficients(t *testing.T) {
	rf := NewITResonantFilter(0x80|64, 0x80|32, false, false)
	rf.SetPlaybackRate(frequency.Frequency(48000))

	dry := volume.Matrix{StaticMatrix: volume.StaticMatrix{1}, Channels: 1}

	wet := rf.Filter(dry)
	expected := dry.StaticMatrix[0] * rf.(*ResonantFilter).a0
	if !almostEqualVol(wet.StaticMatrix[0], expected, 1e-5) {
		t.Fatalf("expected filtered output near %v, got %v",
			expected,
			wet.StaticMatrix[0])
	}
}
