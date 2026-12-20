package mixing

import (
	"errors"
	"fmt"
	"math"

	"github.com/gotracker/playback/mixing/volume"
)

func SpatialMatrix(inputs, outputs int, azimuth, distance float64) (BusMatrix, error) {
	if inputs != 1 && inputs != 2 && inputs != 4 {
		return BusMatrix{}, fmt.Errorf("spatial routing: unsupported source layout %d",
			inputs)
	}

	if !(distance > 0) || math.IsInf(distance, 0) || math.IsNaN(azimuth) || math.IsInf(azimuth, 0) {
		return BusMatrix{}, errors.New("spatial routing: invalid position")
	}

	var levels [4]float64
	switch outputs {
	case 1:
		levels[0] = 1
	case 2:
		right := math.Sin(azimuth)
		levels[0] = math.Sqrt((1 - right) * .5)
		levels[1] = math.Sqrt((1 + right) * .5)
	case 4:
		speakers := [...]int{0, 1, 3, 2, 0}
		angle := math.Mod(azimuth+math.Pi/4, 2*math.Pi)
		if angle < 0 {
			angle += 2 * math.Pi
		}
		sector := min(3, int(angle/(math.Pi/2)))
		fraction := angle - float64(sector)*(math.Pi/2)
		levels[speakers[sector+1]], levels[speakers[sector]] = math.Sincos(fraction)
	default:
		return BusMatrix{}, fmt.Errorf("spatial routing: unsupported speaker layout %d",
			outputs)
	}

	var matrix BusMatrix
	scale := 1 / (float64(inputs) * max(1, distance*distance))
	for output := range outputs {
		for input := range inputs {
			matrix[output][input] = volume.Volume(levels[output] * scale)
		}
	}

	return matrix, nil
}
