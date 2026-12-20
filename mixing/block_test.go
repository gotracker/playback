package mixing

import (
	"testing"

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

func TestStereoBlockScratch(t *testing.T) {
	var scratch blockBuffer
	source := &stereoBlockSource{}
	run := func() {
		source.blocks = 0
		frames := 0
		next, ok := scratch.render(source, sampling.Pos{}, 1, 129, func(offset, size int, lanes blockBuffer) {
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
