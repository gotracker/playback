package mixing

type MixTarget[Input, Output any] interface {
	MixTo(dst Output, src Input) Output
}
