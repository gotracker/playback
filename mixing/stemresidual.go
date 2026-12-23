package mixing

import "cmp"

type stemResidual struct {
	frame int
	lane  int
	units int64
}

func compareResidualFrame(residual stemResidual, frame int) int {
	return cmp.Compare(residual.frame, frame)
}
