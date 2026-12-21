package plugin

import (
	"slices"
	"testing"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/volume"
)

func TestDigiBooster(t *testing.T) {
	for _, cross := range []byte{128, 255} {
		saved := savedDMO(0, 0, 128.0/255, 1, float32(cross)/255)
		copy(saved.Type[:], "DBM0")
		copy(saved.Unique[:], "Echo")
		input := make([]mixing.StereoFrame, 5500)
		input[0][0] = 1
		fallback := splitCheck(t, saved, input, 8000)
		saved.Data = []byte{'E', 'c', 'h', 'o', 0, 128, 255, cross}
		got := splitCheck(t, saved, input, 8000)
		same, other := volume.Volume(256-int(cross))/512, volume.Volume(cross)/512
		first := mixing.StereoFrame{same * 255 / 256, other * 255 / 256}
		second := mixing.StereoFrame{(other*other - same*same) * 255 / 256, 0}
		if !slices.Equal(fallback, got) || got[0][0] != 1.0/256 || got[2672] != first || got[5344] != second {
			t.Fatalf("cross %d: %v %v",
				cross,
				got[2672],
				got[5344])
		}
	}
}

func TestSymMODUnityFeedback(t *testing.T) {
	effect := newTrackerEcho(true, []byte{'E', 'c', 'h', 'o', 1, 2, 0})
	context := Context{Rate: 8000, TickFrames: 80}
	var input, output [321]mixing.StereoFrame
	input[0][0] = 1
	effect.Process(input[:1], output[:1], context)
	if effect.PendingFrames() != 160 {
		t.Fatal("first return not scheduled")
	}

	effect.Process(input[1:161], output[1:161], context)
	if output[160] != input[0] || effect.PendingFrames() != 0 {
		t.Fatal("unity feedback must not schedule an endless drain")
	}

	effect.Process(input[161:], output[161:], context)
	if output[320] != input[0] {
		t.Fatal("unity feedback stopped during playback")
	}
}

func TestSymMODEcho(t *testing.T) {
	for mode, want := range []mixing.StereoFrame{{}, {0.5, 0}, {0, 0.5}, {0, 0.75}, {0.25, 0.25}} {
		if mode == 0 {
			continue
		}

		saved := savedDMO(0)
		copy(saved.Type[:], "SymM")
		copy(saved.Unique[:], "Echo")
		saved.Data = []byte{'E', 'c', 'h', 'o', byte(mode), 2, 1}
		input := make([]mixing.StereoFrame, 700)
		input[0][0] = 1
		if got := splitCheck(t, saved, input, 8000); got[320] != want {
			t.Fatalf("mode %d: %v",
				mode,
				got[320])
		}

		processor := NewBuiltin(saved)
		output := make([]mixing.StereoFrame, len(input))
		processor.Process(input[:80], output[:80], Context{Rate: 8000, BPM: 125})
		processor.SetParameter(0, 0)
		processor.Process(input, output, Context{Rate: 8000, BPM: 125})
		if !slices.Equal(input, output) || processor.PendingFrames() != 0 {
			t.Fatal("disabled echo did not pass dry audio")
		}

		processor.SetParameter(0, float32(mode)/127)
		processor.Process(input[1:], output[1:], Context{Rate: 8000, BPM: 250})
		if output[81] != want || output[80] != (mixing.StereoFrame{}) {
			t.Fatalf("mode %d: frozen delay or tempo change %v",
				mode,
				output[81])
		}
	}
}
