package pcm

type pageRequest struct {
	first int
	ready chan struct{}
}
