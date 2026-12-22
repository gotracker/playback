package itpitch

import (
	"math"
	"testing"
)

func TestSlideRatios(t *testing.T) {
	for step := -256; step <= 256; step++ {
		wantCoarse := int64(math.Round(65536 * math.Exp2(float64(step)/192)))
		wantFine := math.Exp2(float64(step) / 768)
		if CoarseFixed(step) != wantCoarse || Fine(step) != wantFine || FineFixed(step) != int64(math.Round(65536*wantFine)) {
			t.Fatalf("slide ratio mismatch at step %d",
				step)
		}
	}
}
