package filter

import (
	"testing"

	"github.com/gotracker/playback/mixing/volume"
)

func TestBlockFilterHistory(t *testing.T) {
	for _, effect := range []Filter{
		NewAmigaLPF(44100),
		NewITResonantFilter(0xc0, 0xa0, false, false),
		NewITResonantFilter(0xc0, 0xa0, true, true),
		NewITResonantFilter(0xff, 0, false, false),
	} {
		effect.SetPlaybackRate(48000)
		ref := effect.Clone()
		for pass := range 3 {
			var lanes [4][129]volume.Volume
			var want [129]volume.Matrix
			for idx := range want {
				dry := volume.Matrix{Channels: len(lanes)}
				for channel := range lanes {
					sample := volume.Volume((idx+channel*3)%17-8) / 4
					if pass == 2 && idx < 8 {
						sample *= 64
					}

					dry.StaticMatrix[channel] = sample
					lanes[channel][idx] = sample
				}

				want[idx] = ref.Filter(dry)
			}

			for channel := range lanes {
				buf := lanes[channel][:]
				if channel == 0 && pass == 1 {
					effect.(interface{ ProcessMono([]volume.Volume) }).ProcessMono(buf)
				} else {
					effect.(interface{ ProcessChannel(int, []volume.Volume) }).ProcessChannel(channel, buf)
				}

				for idx, got := range buf {
					if got != want[idx].Get(channel) {
						t.Fatalf("%T pass %d channel %d sample %d: got %v want %v",
							effect,
							pass,
							channel,
							idx,
							got,
							want[idx].Get(channel))
					}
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
