package volume

import (
	"math"
	"testing"
)

func TestClearDenormBoundary(t *testing.T) {
	cutoff := math.Float32bits(float32(denormThreshold))
	for _, sign := range []uint32{0, 1 << 31} {
		for _, bits := range []uint32{0, 1, cutoff - 1, cutoff, cutoff + 1, 0x7f800000, 0x7fc00001} {
			value := Volume(math.Float32frombits(bits | sign))
			want := value
			if value > -denormThreshold && value < denormThreshold {
				want = 0
			}

			if math.Float32bits(float32(clearDenorm(value))) != math.Float32bits(float32(want)) {
				t.Fatalf("threshold mismatch for %08x",
					bits|sign)
			}
		}
	}
}
