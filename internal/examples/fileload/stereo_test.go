package main

import (
	"bytes"
	"errors"
	"os"
	"testing"

	"github.com/gotracker/playback/format"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/output"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"
)

func modPlayer(t testing.TB) machine.MachineTicker {
	t.Helper()
	features := []feature.Feature{feature.UseNativeSampleFormat(true),
		feature.IgnoreUnknownEffect{Enabled: true}, feature.SongLoop{Count: 0}}
	data, f, err := format.Load("../../../test/ode_to_protracker.mod", features)
	if err != nil {
		t.Fatal(err)
	}

	var u settings.UserSettings
	if err := f.ConvertFeaturesToSettings(&u, features); err != nil {
		t.Fatal(err)
	}

	p, err := machine.NewMachine(data, u)
	if err != nil {
		t.Fatal(err)
	}

	return p
}

func TestMODStereo(t *testing.T) {
	const pcmFormat = sampling.Format16BitLESigned
	for _, width := range []float32{1, 0.5, 0} {
		a, b := modPlayer(t), modPlayer(t)
		var reference, pcm []byte
		legacy := sampler.NewSampler(48000, 2, width, func(d *output.PremixData) {
			reference = (mixing.Mixer{Channels: 2}).Flatten(d.SamplesLen, d.Data, d.MixerVolume, pcmFormat)
		})
		direct := sampler.NewSampler(48000, 2, width, nil)
		direct.Stereo = &mixing.StereoMixer{}
		ticks, frames := 0, 0
		audible := false
		full := os.Getenv("GOTRACKER_TEST_FULL_MOD") == "1"
		for ticks < 64 || full {
			if ticks == 16384 {
				t.Fatal("expected end of song")
			}

			errA, errB := a.Tick(legacy), b.Tick(direct)
			if errors.Is(errA, song.ErrStopSong) && errors.Is(errB, song.ErrStopSong) {
				break
			}

			if errA != nil || errB != nil {
				t.Fatalf("tick %d: premix %v, direct %v", ticks, errA, errB)
			}

			pcm = direct.Stereo.AppendPCM16LE(pcm[:0])
			if !bytes.Equal(reference, pcm) {
				t.Fatalf("different PCM for width %g on tick %d", width, ticks)
			}

			if !audible {
				for _, b := range pcm {
					if b != 0 {
						audible = true
						break
					}
				}
			}

			ticks++
			frames += len(pcm) / 4
		}

		if !audible {
			t.Fatal("no non-silent audio")
		}

		t.Logf("width %g: %d ticks, %d frames", width, ticks, frames)
	}
}

// Use -benchtime=4077x to benchmark the entire fixture once per run.
func BenchmarkMODStereo(b *testing.B) {
	for _, mode := range []string{"Flatten", "FlattenTo", "Direct"} {
		b.Run(mode, func(b *testing.B) {
			p := modPlayer(b)
			mix := mixing.Mixer{Channels: 2}
			const pcmFormat = sampling.Format16BitLESigned
			pcm := make([]byte, 0, 8192)
			bufs := make([][]byte, 1)
			s := sampler.NewSampler(48000, 2, 1, nil)
			switch mode {
			case "Flatten":
				s.OnGenerate = func(d *output.PremixData) {
					pcm = mix.Flatten(d.SamplesLen, d.Data, d.MixerVolume, pcmFormat)
				}
			case "FlattenTo":
				s.OnGenerate = func(d *output.PremixData) {
					if cap(pcm) < d.SamplesLen*4 {
						pcm = make([]byte, d.SamplesLen*4)
					}
					pcm = pcm[:d.SamplesLen*4]
					bufs[0] = pcm
					mix.FlattenTo(bufs, 2, d.SamplesLen, d.Data, d.MixerVolume, pcmFormat)
				}
			case "Direct":
				s.Stereo = &mixing.StereoMixer{Frames: make([]mixing.StereoFrame, 0, 2048)}
			}

			b.ReportAllocs()
			b.ResetTimer()
			frames := 0
			for i := 0; i < b.N; i++ {
				err := p.Tick(s)
				if errors.Is(err, song.ErrStopSong) {
					b.StopTimer()
					p = modPlayer(b)
					b.StartTimer()
					err = p.Tick(s)
				}

				if err != nil {
					b.Fatal(err)
				}

				if s.Stereo != nil {
					pcm = s.Stereo.AppendPCM16LE(pcm[:0])
				}

				frames += len(pcm) / 4
			}

			b.ReportMetric(float64(frames)/float64(b.N), "frames/op")
		})
	}
}
