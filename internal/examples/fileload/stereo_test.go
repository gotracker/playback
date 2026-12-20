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

func modPlayer(t testing.TB, native bool) machine.MachineTicker {
	t.Helper()
	return modPlayerWithInterpolation(t, native, false)
}

func modPlayerWithInterpolation(t testing.TB, native, cubic bool) machine.MachineTicker {
	t.Helper()
	features := []feature.Feature{feature.UseNativeSampleFormat(native),
		feature.IgnoreUnknownEffect{Enabled: true}, feature.SongLoop{Count: 0}}
	data, f, err := format.Load("../../../test/ode_to_protracker.mod", features...)
	if err != nil {
		t.Fatal(err)
	}

	var u settings.UserSettings
	if err := f.ConvertFeaturesToSettings(&u, features); err != nil {
		t.Fatal(err)
	}

	u.CubicInterpolation = cubic
	p, err := machine.NewMachine(data, u)
	if err != nil {
		t.Fatal(err)
	}

	return p
}

func TestMODCubic(t *testing.T) {
	linear := modPlayer(t, false)
	cubic := modPlayerWithInterpolation(t, false, true)
	native := modPlayerWithInterpolation(t, true, true)
	render := func(player machine.MachineTicker, scalar bool) func() []byte {
		out := sampler.NewSampler(48000, 2, 0.5, nil)
		out.Stereo = &mixing.StereoMixer{DisableBlockVoices: scalar}
		return func() []byte {
			if err := player.Tick(out); err != nil {
				t.Fatal(err)
			}

			return out.Stereo.AppendPCM16LE(nil)
		}
	}

	defaultTick, scalarTick, blockTick := render(linear, false), render(cubic, true), render(native, false)
	changed := false
	for tick := range 64 {
		baseline, want, got := defaultTick(), scalarTick(), blockTick()
		if len(baseline) != len(want) || !bytes.Equal(want, got) {
			t.Fatalf("cubic timing or PCM mismatch on tick %d", tick)
		}

		changed = changed || !bytes.Equal(baseline, got)
	}

	if !changed {
		t.Fatal("cubic option had no effect on playback")
	}
}

func TestMODStereo(t *testing.T) {
	const pcmFormat = sampling.Format16BitLESigned
	for _, width := range []float32{1, 0.5, 0} {
		baseline := modPlayer(t, false)
		var reference, pcm []byte
		formatter := sampling.GetFormatter(pcmFormat)
		legacy := sampler.NewSampler(48000, 2, width, func(d *output.PremixData) {
			var raw mixing.MixBuffer
			raw.Flatten(d.SamplesLen, d.Data)
			reference = raw.ToRenderData(d.SamplesLen, 2, d.MixerVolume, formatter)
		})
		legacy.Mixer().DisableBlockVoices = true
		premix := sampler.NewSampler(48000, 2, width, func(data *output.PremixData) {
			pcm = (mixing.Mixer{Channels: 2}).Flatten(data.SamplesLen, data.Data, data.MixerVolume, pcmFormat)
		})
		var scratch mixing.MixBuffer
		reused := sampler.NewSampler(48000, 2, width, func(data *output.PremixData) {
			scratch.Flatten(data.SamplesLen, data.Data)
			pcm = scratch.AppendPCM(pcm[:0], 2, data.MixerVolume, formatter)
		})
		reused.ReusePremix = true
		modes := []struct {
			name   string
			player machine.MachineTicker
			output *sampler.Sampler
		}{
			{"PremixBlock", modPlayer(t, false), premix},
			{"PremixReuse", modPlayer(t, false), reused},
			{"Direct", modPlayer(t, false), sampler.NewSampler(48000, 2, width, nil)},
			{"Block", modPlayer(t, false), sampler.NewSampler(48000, 2, width, nil)},
			{"BlockNative", modPlayer(t, true), sampler.NewSampler(48000, 2, width, nil)},
		}

		for _, mode := range modes {
			if mode.output.OnGenerate == nil {
				mode.output.Stereo = &mixing.StereoMixer{DisableBlockVoices: mode.name == "Direct"}
			}
		}

		ticks, frames := 0, 0
		audible := false
		full := os.Getenv("GOTRACKER_TEST_FULL_MOD") == "1"
		for ticks < 64 || full {
			if ticks == 16384 {
				t.Fatal("expected end of song")
			}

			err := baseline.Tick(legacy)
			stopped := errors.Is(err, song.ErrStopSong)
			if err != nil && !stopped {
				t.Fatalf("premix tick %d: %v",
					ticks,
					err)
			}
			for _, mode := range modes {
				pcm = pcm[:0]
				result := mode.player.Tick(mode.output)
				if stopped && errors.Is(result, song.ErrStopSong) {
					continue
				}

				if stopped || result != nil {
					t.Fatalf("tick %d: premix %v, %s %v",
						ticks,
						err,
						mode.name,
						result)
				}

				if mode.output.Stereo != nil {
					pcm = mode.output.Stereo.AppendPCM16LE(pcm)
				}

				if !bytes.Equal(reference, pcm) {
					t.Fatalf("different %s PCM for width %g on tick %d",
						mode.name,
						width,
						ticks)
				}
			}

			if stopped {
				break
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
	for _, mode := range []string{"Flatten", "FlattenTo", "PremixBlock", "PremixReuse", "Direct", "Block", "BlockNative"} {
		b.Run(mode, func(b *testing.B) {
			native := mode == "BlockNative"
			p := modPlayer(b, native)
			mix := mixing.Mixer{Channels: 2}
			const pcmFormat = sampling.Format16BitLESigned
			pcm := make([]byte, 0, 8192)
			bufs := make([][]byte, 1)
			s := sampler.NewSampler(48000, 2, 1, nil)
			s.Mixer().DisableBlockVoices = mode == "Flatten" || mode == "FlattenTo"
			switch mode {
			case "Flatten":
				s.OnGenerate = func(d *output.PremixData) {
					pcm = mix.Flatten(d.SamplesLen, d.Data, d.MixerVolume, pcmFormat)
				}
			case "FlattenTo", "PremixBlock":
				s.OnGenerate = func(d *output.PremixData) {
					if cap(pcm) < d.SamplesLen*4 {
						pcm = make([]byte, d.SamplesLen*4)
					}
					pcm = pcm[:d.SamplesLen*4]
					bufs[0] = pcm
					mix.FlattenTo(bufs, 2, d.SamplesLen, d.Data, d.MixerVolume, pcmFormat)
				}
			case "PremixReuse":
				var scratch mixing.MixBuffer
				formatter := sampling.GetFormatter(pcmFormat)
				s.ReusePremix = true
				s.OnGenerate = func(data *output.PremixData) {
					scratch.Flatten(data.SamplesLen, data.Data)
					pcm = scratch.AppendPCM(pcm[:0], 2, data.MixerVolume, formatter)
				}
			case "Direct", "Block", "BlockNative":
				s.Stereo = &mixing.StereoMixer{DisableBlockVoices: mode == "Direct", Frames: make([]mixing.StereoFrame, 0, 2048)}
			}

			b.ReportAllocs()
			b.ResetTimer()
			frames := 0
			for i := 0; i < b.N; i++ {
				err := p.Tick(s)
				if errors.Is(err, song.ErrStopSong) {
					b.StopTimer()
					p = modPlayer(b, native)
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
