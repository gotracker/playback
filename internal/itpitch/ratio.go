package itpitch

import "math"

const maxStep = 255

var coarse [2*maxStep + 1]int64
var fine [2*maxStep + 1]float64

func init() {
	for step := -maxStep; step <= maxStep; step++ {
		coarse[step+maxStep] = int64(math.Round(65536 * math.Exp2(float64(step)/192)))
		fine[step+maxStep] = math.Exp2(float64(step) / 768)
	}
}

func CoarseFixed(step int) int64 {
	if step >= -maxStep && step <= maxStep {
		return coarse[step+maxStep]
	}

	return int64(math.Round(65536 * math.Exp2(float64(step)/192)))
}

func Fine(step int) float64 {
	if step >= -maxStep && step <= maxStep {
		return fine[step+maxStep]
	}

	return math.Exp2(float64(step) / 768)
}

func FineFixed(step int) int64 {
	return int64(math.Round(65536 * Fine(step)))
}
