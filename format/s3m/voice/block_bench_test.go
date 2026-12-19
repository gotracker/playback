package voice

import (
	"fmt"
	"testing"

	"github.com/gotracker/playback/filter"
	s3mPanning "github.com/gotracker/playback/format/s3m/panning"
	s3mVolume "github.com/gotracker/playback/format/s3m/volume"
	"github.com/gotracker/playback/instrument"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/period"
	"github.com/gotracker/playback/player/render"
	"github.com/gotracker/playback/voice/loop"
	"github.com/gotracker/playback/voice/pcm"
)

func BenchmarkPolyphony(b *testing.B) {
	for _, voices := range []int{32, 128} {
		for _, blocks := range []bool{false, true} {
			b.Run(fmt.Sprintf("%d/blocks=%t", voices, blocks), func(b *testing.B) {
				raw := make([]byte, 4096)
				for idx := range raw {
					raw[idx] = byte(13*idx + idx/5)
				}

				inst := makeS3MInstrument()
				inst.Inst = &instrument.PCM[s3mVolume.FineVolume, s3mVolume.Volume, s3mPanning.Panning]{
					Sample:      pcm.NewSample(raw, len(raw), 1, pcm.SampleDataFormat8BitSigned),
					Loop:        &loop.Normal{Settings: loop.Settings{Begin: 120, End: 4090}},
					SustainLoop: &loop.Disabled{},
				}

				sources := make([]s3mTestVoice, voices)
				outputs := make([]render.Channel[period.Amiga], voices)
				positions := make([]sampling.Pos, voices)
				for idx := range sources {
					sources[idx] = makeS3MVoice()
					if err := sources[idx].Setup(&inst); err != nil {
						b.Fatal(err)
					}

					sources[idx].Attack()
					outputs[idx].GlobalVolume = 0.91
					outputs[idx].OutputFilter = filter.NewAmigaLPF(48000)
					positions[idx].Pos = idx * 23
				}

				bus := &mixing.StereoMixer{DisableBlockVoices: !blocks}
				bus.Begin(960, 1)
				b.ReportAllocs()
				b.ResetTimer()
				for range b.N {
					bus.Begin(960, 1)
					for idx, source := range sources {
						positions[idx] = bus.MixVoice(idx, panning.CenterAhead, source, &outputs[idx], positions[idx], .125+.013*float32(idx))
					}
				}
			})
		}
	}
}
