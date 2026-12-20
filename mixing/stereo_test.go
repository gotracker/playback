package mixing

import (
	"testing"

	"github.com/gotracker/playback/mixing/panning"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
)

type testStream struct {
	value volume.Matrix
	calls int
}

func (s *testStream) GetSample(pos sampling.Pos) volume.Matrix {
	return s.value
}

func (s *testStream) ApplyFilter(x volume.Matrix) volume.Matrix {
	s.calls++
	return x
}

func TestVoiceWorkersIncludeCaller(t *testing.T) {
	for _, count := range []int{1, 2, 4} {
		pool, err := NewVoiceWorkers(count, 4, 1)
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(pool.Close)
		background := 0
		for index := range pool.workers {
			if pool.workers[index].start != nil {
				background++
			}
		}

		if len(pool.workers) != count || background != count-1 {
			t.Fatalf("width %d: got %d renderers and %d background workers",
				count,
				len(pool.workers),
				background)
		}
	}
}

func TestStereoMatchesPanStages(t *testing.T) {
	pans := []panning.Position{
		panning.CenterAhead, panning.SurroundPosition,
		{Distance: 1}, {Angle: 0.72, Distance: 2.1}, {Distance: 0},
	}
	var bus StereoMixer
	var src testStream
	for _, width := range []float32{0, 0.25, 0.9, 1} {
		center := PanMixerStereo.GetMixingMatrix(panning.CenterAhead, width)
		for _, pan := range pans {
			gains := PanMixerStereo.GetMixingMatrix(pan, width).Apply(1)
			for _, ch := range []int{0, 1, 2, 4} {
				for _, x := range []volume.Volume{0, 0.125, -0.85, 1e-19, 1.1e-18, 2} {
					src.value = volume.Matrix{Channels: ch, StaticMatrix: volume.StaticMatrix{x, -0.25, 0.47, -1}}
					bus.Begin(1, width)
					bus.MixVoice(0, pan, &src, &src, sampling.Pos{}, 1)
					want := gains.ApplyToMatrix(center.ApplyToMatrix(src.value.Apply(1)))
					if bus.Frames[0] != (StereoFrame{want.Get(0), want.Get(1)}) {
						t.Fatalf("pan %v width %g ch %d x %g: got %v want %v", pan, width, ch, x, bus.Frames[0], want)
					}
				}
			}
		}
	}
}

func TestStereoCrossfeedAndMute(t *testing.T) {
	src := &testStream{value: volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{1, -0.5}}}
	routes := 0
	bus := StereoMixer{Route: func(slot int, preset StereoMatrix) StereoMatrix {
		routes++
		if slot == 1 {
			return StereoMatrix{}
		}

		return StereoMatrix{{0, -1}, {1, 0.5}}
	}}
	bus.Begin(8, 1)
	for slot := range 2 {
		got := bus.MixVoice(slot, panning.CenterAhead, src, src, sampling.Pos{}, 0.375)
		if got != (sampling.Pos{Pos: 3}) {
			t.Fatal(got)
		}
	}

	if src.calls != 16 || routes != 2 {
		t.Fatalf("filter calls %d, routes %d", src.calls, routes)
	}

	center := PanMixerStereo.GetMixingMatrix(panning.CenterAhead, 1).ApplyToMatrix(src.value)
	want := StereoFrame{-center.Get(1), center.Get(0) + 0.5*center.Get(1)}
	for _, f := range bus.Frames {
		if f != want {
			t.Fatalf("got %v want %v", f, want)
		}
	}

	bus.Begin(0, 1)
	bus.Begin(3, 1)
	for _, f := range bus.Frames {
		if f != (StereoFrame{}) {
			t.Fatal("stale audio after tick length changed")
		}
	}
}

func TestStereoPremixOffset(t *testing.T) {
	var m StereoMixer
	m.Begin(3, 1)
	flushes := 0
	d := Data{
		Data: MixBuffer{
			{
				Channels:     1,
				StaticMatrix: volume.StaticMatrix{2},
			},
		},
		Pos:    1,
		Volume: 0.5,
		PanMatrix: volume.Matrix{
			Channels:     2,
			StaticMatrix: volume.StaticMatrix{1, -1},
		},
		Flush: func() { flushes++ },
	}

	if err := m.AddPremix(d); err != nil {
		t.Fatal(err)
	}

	m.ApplyMaster(0.5)
	if flushes != 1 || m.Frames[1] != (StereoFrame{0.5, -0.5}) || m.Frames[0] != (StereoFrame{}) || m.Frames[2] != (StereoFrame{}) {
		t.Fatalf("flushes %d, frames %v", flushes, m.Frames)
	}

	d.Pos = 3
	if err := m.AddPremix(d); err == nil {
		t.Fatal("expected offset error")
	}
}

func BenchmarkStereoBus(b *testing.B) {
	for _, name := range []string{"Diagonal", "Crossfeed"} {
		b.Run(name, func(b *testing.B) {
			var m StereoMixer
			if name == "Crossfeed" {
				m.Route = func(_ int, _ StereoMatrix) StereoMatrix { return StereoMatrix{{0.9, 0.1}, {-0.2, 0.8}} }
			}

			src := &testStream{value: volume.Matrix{Channels: 2, StaticMatrix: volume.StaticMatrix{0.2, -0.12}}}
			const frames, voices = 960, 32
			m.Begin(frames, 1)
			pcm := make([]byte, 0, frames*4)
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				m.Begin(frames, 1)
				for slot := range voices {
					m.MixVoice(slot, panning.CenterAhead, src, src, sampling.Pos{}, 1)
				}

				m.ApplyMaster(1.0 / voices)
				pcm = m.AppendPCM16LE(pcm[:0])
			}
		})
	}
}
