package mixing

import (
	"testing"
	"time"

	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/mixing/volume"
)

type stereoBlockSource struct {
	blocks int
}

func (*stereoBlockSource) BlockChannels() int { return 2 }

func (src *stereoBlockSource) RenderStereo(left, right []volume.Volume, pos sampling.Pos, step float32) sampling.Pos {
	src.blocks++
	for idx := range left {
		left[idx] = volume.Volume(pos.Pos + 1)
		right[idx] = -left[idx]
		pos.Add(step)
	}

	return pos
}

func TestBlockTimes(t *testing.T) {
	var times BlockTimes
	if times.Summary() != (TimingSummary{}) {
		t.Fatal("nonempty initial window")
	}

	for sample := 100; sample > 0; sample-- {
		times.Record(time.Duration(sample) * time.Microsecond)
	}

	if got := times.Summary(); got.Median != 50500 || got.P99 != 99000 || got.Max != 100000 {
		t.Fatalf("percentiles: %+v", got)
	}

	for range len(times.samples) {
		times.Record(17)
	}

	if times.Count() != 1124 || times.Summary() != (TimingSummary{17, 17, 17}) {
		t.Fatal("old samples survived wraparound")
	}
}

func TestStereoBlockScratch(t *testing.T) {
	var scratch blockBuffer
	var stats Telemetry
	source := &stereoBlockSource{}
	run := func() {
		source.blocks = 0
		frames := 0
		next, ok := scratch.render(source, sampling.Pos{}, sampling.NewIncrement(1), 129, &stats, func(offset, size int, lanes blockBuffer) {
			for idx := range size {
				want := volume.Volume(offset + idx + 1)
				if lanes[0][idx] != want || lanes[1][idx] != -want {
					t.Fatalf("invalid stereo pair at frame %d",
						offset+idx)
				}
			}

			frames += size
		})
		if !ok || next.Pos != 129 || frames != 129 || source.blocks != 2 {
			t.Fatalf("rendered %d frames in %d blocks, next %v",
				frames,
				source.blocks,
				next)
		}
	}

	if allocs := testing.AllocsPerRun(100, run); allocs != 0 {
		t.Fatalf("warmed stereo scratch allocated %g objects",
			allocs)
	}
}
