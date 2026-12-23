package mixing

type Mixable[T any] interface {
	Mix(dst, src T)
}
