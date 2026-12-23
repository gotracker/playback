package main

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/pull"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"
)

func pullOutput(rate int) *sampler.Sampler {
	out := sampler.NewSampler(rate, 2, 0.5, nil)
	out.Stereo = &mixing.StereoMixer{}
	return out
}

func pullRenderer(tb testing.TB, source machine.MachineTicker, rate int) *pull.Renderer {
	tb.Helper()
	player, err := pull.New(source, pullOutput(rate))
	if err != nil {
		tb.Fatal(err)
	}

	return player
}

func BenchmarkPullCallbacks(b *testing.B) {
	for _, workload := range []struct {
		name  string
		sizes []int
	}{
		{"Short", []int{32, 64, 128, 256}},
		{"Mixed", []int{1, 31, 127, 128, 129, 511, 959, 960, 961, 1537, 2048}},
		{"Long", []int{1024, 1537, 2048}},
	} {
		b.Run(workload.name, func(b *testing.B) {
			depth := slices.Max(workload.sizes)
			prime := func() *pull.Buffer {
				player := pullRenderer(b, modPlayer(b, false), 48000)
				buffer, err := pull.NewBuffer(player, depth)
				if err != nil {
					b.Fatal(err)
				}

				if _, err := buffer.Fill(depth); err != nil {
					b.Fatal(err)
				}

				return buffer
			}

			buffer := prime()
			dst := make([]mixing.StereoFrame, depth)
			var reads, fills mixing.BlockTimes
			request := 0
			b.ReportAllocs()
			for b.Loop() {
				size := workload.sizes[request%len(workload.sizes)]
				request++
				start := time.Now()
				count, err := buffer.Read(dst[:size])
				reads.Record(time.Since(start))
				if count != size || err != nil {
					b.Fatal(count, err)
				}

				start = time.Now()
				count, err = buffer.Fill(size)
				fills.Record(time.Since(start))
				if errors.Is(err, song.ErrStopSong) {
					b.StopTimer()
					buffer = prime()
					b.StartTimer()
				} else if count != size || err != nil {
					b.Fatal(count, err)
				}
			}

			report := func(name string, times mixing.TimingSummary) {
				b.ReportMetric(float64(times.Median), name+"-median-ns")
				b.ReportMetric(float64(times.P99), name+"-p99-ns")
				b.ReportMetric(float64(times.Max), name+"-max-ns")
			}

			report("read", reads.Summary())
			report("fill", fills.Summary())
			b.ReportMetric(float64(depth), "lead-frames")
		})
	}
}

func TestCovoxInstrumentBus(t *testing.T) {
	data := trackerSequence("it", []sequenceCell{{inst: 1}, {}})
	player, err := machine.NewMachine(data, settings.UserSettings{Player: settings.PlayerPT2, Platform: settings.PlatformCovox})
	if err != nil {
		t.Fatal(err)
	}

	graph, err := mixing.NewBusGraph([]mixing.Bus{
		{Kind: mixing.InstrumentBus, Channels: 2, Sends: []mixing.BusSend{{To: 1, Matrix: mixing.BusMatrix{{1}, {0, 1}}}}},
		{Kind: mixing.MasterBus, Channels: 2, Effects: []mixing.BusEffect{mixing.Delay(64, 1, 0)}},
	}, 960)
	if err != nil {
		t.Fatal(err)
	}

	plan, err := graph.PrepareSources(mixing.SourceRoutes{Instruments: map[int][]mixing.BusSend{
		1: {{To: 0, Matrix: mixing.BusMatrix{{1}}}},
	}})
	if err != nil {
		t.Fatal(err)
	}

	if err := graph.SetSources(plan); err != nil {
		t.Fatal(err)
	}

	out := pullOutput(48000)
	out.StereoSeparation = 1
	out.Stereo.Graph = graph
	if err := player.Tick(out); err != nil {
		t.Fatal(err)
	}

	check := func(stage string) {
		t.Helper()
		if fmEnergy(out.Stereo.Frames) == 0 {
			t.Fatalf("silent Covox %s",
				stage)
		}
		for index, pair := range out.Stereo.Frames {
			if pair[0] != pair[1] {
				t.Fatalf("Covox %s frame %d: left %g, right %g",
					stage,
					index,
					pair[0],
					pair[1])
			}
		}
	}

	check("bus")
	if !out.Stereo.Drain() {
		t.Fatal("missing delay tail")
	}

	check("tail")
}

func TestInstrumentBuses(t *testing.T) {
	work := itWorkload{channels: 8, speed: 4, noteRows: 2, envelopes: true, retrigger: true}
	baseline, player := work.player(t), work.player(t)
	ref, out := pullOutput(8000), pullOutput(8000)
	identity := mixing.BusMatrix{{1}, {0, 1}}
	graph, err := mixing.NewBusGraph([]mixing.Bus{
		{Kind: mixing.InstrumentBus, Channels: 2, Sends: []mixing.BusSend{{To: 1, Matrix: identity}}},
		{Kind: mixing.MasterBus, Channels: 2},
	}, 160)
	if err != nil {
		t.Fatal(err)
	}

	var plans [2]*mixing.SourcePlan
	for mode, matrix := range []mixing.BusMatrix{identity, {{0, 1}, {1}}} {
		routes := mixing.SourceRoutes{Instruments: make(map[int][]mixing.BusSend)}
		for instrument := range 4 * work.channels {
			routes.Instruments[instrument+1] = []mixing.BusSend{{To: 0, Matrix: matrix}}
		}

		plans[mode], err = graph.PrepareSources(routes)
		if err != nil {
			t.Fatal(err)
		}
	}

	var stats mixing.Telemetry
	out.Stereo.Telemetry = &stats
	out.Stereo.Graph = graph
	ref.Stereo.DisableBlockVoices = true
	for tick := range 256 {
		if err := graph.SetSources(plans[tick%2]); err != nil {
			t.Fatal(err)
		}

		if err := baseline.Tick(ref); err != nil {
			t.Fatal(err)
		}

		if err := player.Tick(out); err != nil {
			t.Fatal(err)
		}

		if len(out.Stereo.Frames) != len(ref.Stereo.Frames) {
			t.Fatal("different tick lengths")
		}

		for index, want := range ref.Stereo.Frames {
			if tick%2 != 0 {
				want[0], want[1] = want[1], want[0]
			}

			if got := out.Stereo.Frames[index]; got != want {
				t.Fatalf("tick %d frame %d: got %v, want %v",
					tick,
					index,
					got,
					want)
			}
		}
	}

	if stats.VoiceSteals == 0 || stats.VoiceBlocks.Count() == 0 || !errors.Is(player.Tick(out), song.ErrStopSong) {
		t.Fatal("expected active past-note replacement, block rendering and song end")
	}
}

func TestPullPlayback(t *testing.T) {
	for _, fixture := range []struct {
		name string
		load func(testing.TB) machine.MachineTicker
	}{
		{"MOD", func(tb testing.TB) machine.MachineTicker { return modPlayer(tb, false) }},
		{"IT", itWorkload{channels: 8, speed: 4, noteRows: 2, envelopes: true, retrigger: true}.player},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			const rate = 8000
			reference, output := fixture.load(t), pullOutput(rate)
			var want []mixing.StereoFrame
			ticks := 0
			for ; ; ticks++ {
				if ticks >= 10000 {
					t.Fatal("expected end of song")
				}

				err := reference.Tick(output)
				if errors.Is(err, song.ErrStopSong) {
					break
				}

				if err != nil {
					t.Fatal(err)
				}

				want = append(want, output.Stereo.Frames...)
			}

			if len(want) == 0 {
				t.Fatal("empty reference")
			}

			const capacity = 2048
			sizes := [...]int{1, 31, 63, 127, 128, 129, 159, 160, 161, 511, 960, 1024, 1537, capacity}
			for _, buffered := range []bool{false, true} {
				source := fixture.load(t)
				renderer := pullRenderer(t, source, rate)
				read := renderer.Render
				var ring *pull.Buffer
				if buffered {
					var err error
					ring, err = pull.NewBuffer(renderer, capacity)
					if err != nil {
						t.Fatal(err)
					}
					read = ring.Read
				}

				var dst [capacity]mixing.StereoFrame
				position := 0
				for request := 0; ; request++ {
					if ring != nil {
						_, err := ring.Fill(capacity - ring.Buffered())
						if err != nil && !errors.Is(err, song.ErrStopSong) {
							t.Fatal(err)
						}

						if renderer.Frame() != uint64(position+ring.Buffered()) {
							t.Fatalf("incorrect render lead at frame %d", position)
						}
					}

					size := sizes[request%len(sizes)]
					count, err := read(dst[:size])
					valid := min(size, len(want)-position)
					if count != valid || !slices.Equal(dst[:count], want[position:position+valid]) {
						t.Fatalf("buffered=%t at frame %d: request %d returned %d, %v",
							buffered,
							position,
							size,
							count,
							err)
					}

					position += count
					if count < size {
						if !errors.Is(err, song.ErrStopSong) {
							t.Fatalf("expected stop, got %v",
								err)
						}

						for _, frame := range dst[count:size] {
							if frame != (mixing.StereoFrame{}) {
								t.Fatal("nonzero output past end")
							}
						}

						break
					}

					if err != nil {
						t.Fatal(err)
					}
				}

				type positioned interface{ GetPosition() machine.Position }
				if renderer.Frame() != uint64(len(want)) || source.(positioned).GetPosition() != reference.(positioned).GetPosition() {
					t.Fatalf("buffered=%t: wrong final position after %d frames",
						buffered,
						renderer.Frame())
				}
			}

			t.Logf("%d ticks, %d frames, %d callback sizes, direct and buffered",
				ticks,
				len(want),
				len(sizes))
		})
	}
}
