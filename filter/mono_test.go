package filter

import (
	"testing"

	"github.com/gotracker/playback/mixing/volume"
)

func TestMonoFilterHistory(t *testing.T) {
	for _, effect := range []Filter{
		NewAmigaLPF(44100),
		NewITResonantFilter(0xc0, 0xa0, false, false),
		NewITResonantFilter(0xc0, 0xa0, true, true),
		NewITResonantFilter(0xff, 0, false, false),
	} {
		effect.SetPlaybackRate(48000)
		ref := effect.Clone()
		for pass := range 3 {
			buf := []volume.Volume{0.3, -0.4, 1, 0, 2, -4, 0.7, 0.13, 0, 0, 0}
			want := make([]volume.Volume, len(buf))
			for idx, sample := range buf {
				want[idx] = ref.Filter(volume.Matrix{Channels: 1, StaticMatrix: volume.StaticMatrix{sample}}).Get(0)
			}

			effect.(interface{ ProcessMono([]volume.Volume) }).ProcessMono(buf)
			for idx, got := range buf {
				if got != want[idx] {
					t.Fatalf("%T pass %d sample %d: got %v want %v",
						effect,
						pass,
						idx,
						got,
						want[idx])
				}
			}

			effect.UpdateEnv(12)
			ref.UpdateEnv(12)
			dry := volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{-.125, .25}}
			if effect.Filter(dry) != ref.Filter(dry) {
				t.Fatalf("%T did not preserve filter history",
					effect)
			}
		}
	}
}
