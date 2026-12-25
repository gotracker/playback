package component

import (
	"testing"

	"github.com/gotracker/playback/frequency"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/volume"
)

func TestInstrumentAttackRamp(t *testing.T) {
	for _, test := range []struct {
		rate, attack, decay int
	}{
		{44100, 44, 221},
		{48000, 48, 240},
	} {
		ramp := NewSampleRamp(true)
		prepare := func(frames int, gain volume.Volume, attack uint16, length int) {
			t.Helper()
			ramp.SetVolumeRampUp(attack)
			ramp.PrepareRamp(frequency.Frequency(test.rate), frames, gain, 1, panning.CenterAhead, panning.CompatibleFT2)
			if got := ramp.StereoGainRamp().Length(); got != length {
				t.Fatalf("rate %d gain %g attack %d: got %d frames, want %d",
					test.rate,
					gain,
					attack,
					got,
					length)
			}
		}

		prepare(12, 1, 0, test.decay)
		ramp.RestartSampleRamp()
		prepare(512, 0.5, 101, test.attack)
		prepare(512, 1, 101, test.attack)
		prepare(512, 0, 101, test.decay)
		prepare(512, 1, 1, 1)
	}
}

func TestSampleRampGateAndCut(t *testing.T) {
	for _, test := range []struct {
		profile panning.MixProfile
		attack  int
		decay   int
	}{
		{panning.Compatible, 16, 42},
		{panning.CompatibleFT2, 221, 221},
	} {
		ramp := NewSampleRamp(true)
		ramp.PrepareRamp(44100, 512, 1, 1, panning.CenterAhead, test.profile)
		if !ramp.Audible() || ramp.StereoGainRamp().Length() != test.attack {
			t.Fatalf("profile %v: attack %d",
				test.profile,
				ramp.StereoGainRamp().Length())
		}

		ramp.PrepareRamp(44100, 512, 1, 0, panning.CenterAhead, test.profile)
		if ramp.Cutting() || ramp.Audible() || ramp.StereoGainRamp().Length() != test.decay {
			t.Fatalf("profile %v: zero gate did not fade",
				test.profile)
		}

		ramp.PrepareRamp(44100, 512, 1, 1, panning.CenterAhead, test.profile)
		ramp.StartCut()
		for frame := 0; frame <= test.decay; frame++ {
			if frame%32 == 0 {
				ramp.PrepareRamp(44100, 32, 0, 1, panning.CenterAhead, test.profile)
			}
			if ramp.PastCut() != (frame == test.decay) {
				t.Fatalf("profile %v: unexpected cut state at frame %d",
					test.profile,
					frame)
			}
		}

		ramp.RestartSampleRamp()
		if !ramp.IntegerMix() || ramp.Cutting() || ramp.StereoGainRamp() != nil {
			t.Fatal("restart did not clear the previous cut")
		}
	}
}
