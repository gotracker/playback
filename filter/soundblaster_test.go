package filter

import (
	"math"
	"testing"

	"github.com/gotracker/playback/mixing/volume"
)

func TestSoundBlasterLPF(t *testing.T) {
	var filter SoundBlasterLPF
	for _, rate := range []int{44100, 48000} {
		filter.SetPlaybackRate(rate)
		var impulse [256]float64
		for idx := range impulse {
			var input volume.Volume
			if idx == 0 {
				input = 1
			}

			filter.SetPlaybackRate(rate)
			impulse[idx] = float64(filter.ProcessChannel(0, input))
			if filter.ProcessChannel(1, 0) != 0 {
				t.Fatal("left impulse leaked to right")
			}
		}

		for _, hz := range []float64{0, 1000, 3200, 6400, 12000} {
			angle := math.Pi * hz / float64(rate)
			var cosine, sine float64
			for idx, sample := range impulse {
				imaginary, real := math.Sincos(2 * angle * float64(idx))
				cosine += real * sample
				sine += imaginary * sample
			}

			ratio := math.Tan(angle) / math.Tan(math.Pi*3200/float64(rate))
			want := 1 / math.Sqrt(1+math.Pow(ratio, 4))
			gain := math.Hypot(cosine, sine)
			if math.Abs(gain-want) > 1e-6 {
				t.Fatalf("%d Hz output, %.0f Hz: gain %g, want %g",
					rate,
					hz,
					gain,
					want)
			}

			t.Logf("%d Hz output, %.0f Hz: %.3f dB",
				rate,
				hz,
				20*math.Log10(gain))
		}
	}
}
