package mixing

import "cmp"

type stemResidual struct {
	frame int
	lane  int
	units int32
}

func compareResidualFrame(residual stemResidual, frame int) int {
	return cmp.Compare(residual.frame, frame)
}
