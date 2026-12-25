package feature

type Sequence struct {
	Index int
}

func SequenceIndex(features []Feature, fallback int) int {
	for _, option := range features {
		if choice, ok := option.(Sequence); ok {
			fallback = choice.Index
		}
	}

	return fallback
}
